// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/oauth2/clientcredentials"
)

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func envDefault(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

const publishHelp = `Usage: hangar publish --server URL --product SLUG --version X.Y.Z --artifact FILE[#PLATFORM] ... [flags]

Creates the release as a draft (or continues a draft from an earlier run), uploads the
artifacts, publishes it and puts it on the --channel(s). Run again after a failure: steps
already done are skipped.

Authentication, in this order:
  --token / $HANGAR_TOKEN                      an access token you already have
  --client-id, --client-secret, --token-url    the client-credentials grant
    ($HANGAR_CLIENT_ID, $HANGAR_CLIENT_SECRET, $HANGAR_TOKEN_URL; --issuer/$HANGAR_ISSUER
    finds the token URL by OIDC discovery)

Flags:
`

func publish(args []string) error {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), publishHelp); fs.PrintDefaults() }
	server := fs.String("server", envDefault("HANGAR_SERVER", ""), "Hangar's base URL ($HANGAR_SERVER)")
	product := fs.String("product", envDefault("HANGAR_PRODUCT", ""), "product slug ($HANGAR_PRODUCT)")
	ver := fs.String("version", "", "release version (semver, no leading v)")
	notes := fs.String("notes", "", "release notes (Markdown)")
	notesFile := fs.String("notes-file", "", "read the release notes from this file")
	var artifacts, extras, requires, channels listFlag
	fs.Var(&artifacts, "artifact", "an installable file, FILE or FILE#PLATFORM (default platform any); repeatable")
	fs.Var(&extras, "extra", "an extra file (symbols, checksums), FILE or FILE#PLATFORM; repeatable")
	fs.Var(&requires, "requires", "a requires entry, KEY=VALUE; repeatable")
	fs.Var(&channels, "channel", "put the release on this channel after publishing; repeatable")
	rollout := fs.Int("rollout", 100, "rollout percent on the channels (1-100)")
	allowDowngrade := fs.Bool("allow-downgrade", false, "allow moving a channel to an older version")
	noPublish := fs.Bool("draft", false, "upload only: leave the release a draft")
	token := fs.String("token", "", "bearer access token ($HANGAR_TOKEN)")
	clientID := fs.String("client-id", envDefault("HANGAR_CLIENT_ID", ""), "OAuth client ID for client credentials ($HANGAR_CLIENT_ID)")
	clientSecret := fs.String("client-secret", "", "OAuth client secret ($HANGAR_CLIENT_SECRET)")
	tokenURL := fs.String("token-url", envDefault("HANGAR_TOKEN_URL", ""), "token endpoint ($HANGAR_TOKEN_URL)")
	issuer := fs.String("issuer", envDefault("HANGAR_ISSUER", ""), "OIDC issuer, to discover the token endpoint ($HANGAR_ISSUER)")
	scope := fs.String("scope", envDefault("HANGAR_SCOPE", "hangar.publish"), "scopes to request ($HANGAR_SCOPE)")
	resource := fs.String("resource", envDefault("HANGAR_RESOURCE", ""), "resource indicator (RFC 8707) to request, default --server ($HANGAR_RESOURCE)")
	timeout := fs.Duration("timeout", 10*time.Minute, "overall timeout")
	fs.Parse(args)

	if *token == "" {
		*token = os.Getenv("HANGAR_TOKEN")
	}
	if *clientSecret == "" {
		*clientSecret = os.Getenv("HANGAR_CLIENT_SECRET")
	}
	*server = strings.TrimRight(*server, "/")
	switch {
	case *server == "":
		return errors.New("--server is required")
	case *product == "":
		return errors.New("--product is required")
	case *ver == "":
		return errors.New("--version is required")
	case len(artifacts) == 0 && !*noPublish:
		return errors.New("at least one --artifact is required")
	}
	if *notesFile != "" {
		b, err := os.ReadFile(*notesFile)
		if err != nil {
			return err
		}
		*notes = string(b)
	}
	req := map[string]string{}
	for _, kv := range requires {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("--requires %q: want KEY=VALUE", kv)
		}
		req[k] = v
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	if *token == "" {
		if *clientID == "" {
			return errors.New("no credentials: set --token, or --client-id and --client-secret")
		}
		if *tokenURL == "" && *issuer != "" {
			u, err := discoverTokenURL(ctx, *issuer)
			if err != nil {
				return err
			}
			*tokenURL = u
		}
		if *tokenURL == "" {
			return errors.New("--token-url or --issuer is required with --client-id")
		}
		res := *resource
		if res == "" {
			res = *server
		}
		cc := clientcredentials.Config{ClientID: *clientID, ClientSecret: *clientSecret, TokenURL: *tokenURL, Scopes: strings.Fields(*scope),
			EndpointParams: url.Values{"resource": {res}}}
		t, err := cc.Token(ctx)
		if err != nil {
			return fmt.Errorf("getting a token: %w", err)
		}
		*token = t.AccessToken
	}

	c := &apiClient{server: *server, base: *server + "/api/v1/products/" + url.PathEscape(*product), token: *token, http: &http.Client{}}
	relPath := "/releases/" + url.PathEscape(*ver)

	// 1. The release: create it, or pick up where an earlier run stopped.
	var rel struct {
		Version   string `json:"version"`
		State     string `json:"state"`
		Artifacts []struct {
			Name, Platform, Role, SHA256 string
		} `json:"artifacts"`
	}
	status, err := c.do(ctx, "POST", "/releases", map[string]any{"version": *ver, "notes": *notes, "requires": req}, &rel)
	if status == http.StatusConflict {
		if _, err = c.do(ctx, "GET", relPath, nil, &rel); err != nil {
			return err
		}
		fmt.Printf("release %s exists (%s)\n", rel.Version, rel.State)
	} else if err != nil {
		return err
	} else {
		fmt.Printf("created draft %s\n", rel.Version)
	}

	// 2. The artifacts.
	if rel.State == "draft" {
		have := map[string]string{}
		for _, a := range rel.Artifacts {
			have[a.Name] = a.SHA256
		}
		upload := func(spec, role string) error {
			path, platform, _ := strings.Cut(spec, "#")
			if platform == "" {
				platform = "any"
			}
			name := filepath.Base(path)
			sum, size, err := fileSHA256(path)
			if err != nil {
				return err
			}
			if have[name] == sum {
				fmt.Printf("  %s already uploaded\n", name)
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			ct := mime.TypeByExtension(filepath.Ext(name))
			if ct == "" {
				ct = "application/octet-stream"
			}
			if lim := c.limits(ctx); lim != nil && size > lim.SinglePutMax {
				if err := c.chunked(ctx, relPath, f, chunkedFile{name: name, platform: platform, role: role, sha: sum, size: size, contentType: ct}, lim); err != nil {
					return fmt.Errorf("uploading %s: %w", name, err)
				}
			} else {
				h := http.Header{"X-Hangar-Platform": {platform}, "X-Hangar-Role": {role}, "X-Hangar-Sha256": {sum}, "Content-Type": {ct}}
				if _, err := c.upload(ctx, relPath+"/artifacts/"+url.PathEscape(name), f, size, h); err != nil {
					return fmt.Errorf("uploading %s: %w", name, err)
				}
			}
			fmt.Printf("  uploaded %s (%s, %s, %d bytes, sha256 %s)\n", name, platform, role, size, sum)
			return nil
		}
		for _, a := range artifacts {
			if err := upload(a, "installable"); err != nil {
				return err
			}
		}
		for _, a := range extras {
			if err := upload(a, "extra"); err != nil {
				return err
			}
		}
		if *noPublish {
			fmt.Println("left as a draft")
			return nil
		}
		// 3. Publish.
		if _, err := c.do(ctx, "POST", relPath+"/publish", map[string]any{}, &rel); err != nil {
			return err
		}
		fmt.Printf("published %s\n", rel.Version)
	} else if rel.State == "yanked" {
		return fmt.Errorf("release %s is yanked", rel.Version)
	}

	// 4. The channels.
	for _, ch := range channels {
		body := map[string]any{"version": rel.Version, "allow_downgrade": *allowDowngrade, "rollout_percent": *rollout}
		if _, err := c.do(ctx, "PUT", "/channels/"+url.PathEscape(ch)+"/release", body, nil); err != nil {
			return fmt.Errorf("channel %s: %w", ch, err)
		}
		fmt.Printf("%s is current on %s (%d%%)\n", rel.Version, ch, *rollout)
	}
	return nil
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func discoverTokenURL(ctx context.Context, issuer string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var m struct {
		TokenEndpoint string `json:"token_endpoint"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&m) != nil || m.TokenEndpoint == "" {
		return "", fmt.Errorf("OIDC discovery at %s failed (%s)", issuer, resp.Status)
	}
	return m.TokenEndpoint, nil
}

type apiClient struct {
	server      string // Hangar's base URL
	base, token string
	http        *http.Client
}

type apiErr struct {
	Status  int
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *apiErr) Error() string {
	return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message)
}

func (c *apiClient) send(req *http.Request, out any) (int, error) {
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hangar-publish/"+version)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		e := &apiErr{Status: resp.StatusCode}
		if json.Unmarshal(b, e) != nil || e.Code == "" {
			e.Code, e.Message = http.StatusText(resp.StatusCode), strings.TrimSpace(string(b))
		}
		return resp.StatusCode, e
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (c *apiClient) do(ctx context.Context, method, path string, body, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.send(req, out)
}

func (c *apiClient) upload(ctx context.Context, path string, body io.Reader, size int64, h http.Header) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "PUT", c.base+path, body)
	if err != nil {
		return 0, err
	}
	req.ContentLength = size
	for k, v := range h {
		req.Header[k] = v
	}
	return c.send(req, nil)
}
