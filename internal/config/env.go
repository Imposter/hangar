// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// applyEnv sets every scalar field from an environment variable named after its YAML path:
// prefix, then each key upper-cased, joined with "_". auth.client_secret is
// HANGAR_AUTH_CLIENT_SECRET; storage.s3.use_path_style is HANGAR_STORAGE_S3_USE_PATH_STYLE.
// Lists take comma-separated values. auth.dev_user is created when any of its variables is set.
func applyEnv(c *Config, prefix string, lookup func(string) (string, bool)) error {
	return envStruct(reflect.ValueOf(c).Elem(), prefix, lookup)
}

var (
	durationType = reflect.TypeOf(Duration(0))
	byteSizeType = reflect.TypeOf(ByteSize(0))
)

func envStruct(v reflect.Value, prefix string, lookup func(string) (string, bool)) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		key := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if key == "" || key == "-" {
			continue
		}
		name := prefix + "_" + strings.ToUpper(key)
		fv := v.Field(i)
		if err := envValue(fv, name, lookup); err != nil {
			return err
		}
	}
	return nil
}

func envValue(fv reflect.Value, name string, lookup func(string) (string, bool)) error {
	switch {
	case fv.Kind() == reflect.Struct:
		return envStruct(fv, name, lookup)
	case fv.Kind() == reflect.Pointer && fv.Type().Elem().Kind() == reflect.Struct:
		// Create the struct only if one of its variables is set.
		tmp := reflect.New(fv.Type().Elem())
		if fv.IsNil() {
			if !anyEnv(fv.Type().Elem(), name, lookup) {
				return nil
			}
		} else {
			tmp = fv
		}
		if err := envStruct(tmp.Elem(), name, lookup); err != nil {
			return err
		}
		fv.Set(tmp)
		return nil
	}
	s, ok := lookup(name)
	if !ok {
		return nil
	}
	if err := setScalar(fv, s); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func anyEnv(t reflect.Type, prefix string, lookup func(string) (string, bool)) bool {
	for i := 0; i < t.NumField(); i++ {
		key := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
		if key == "" {
			continue
		}
		if _, ok := lookup(prefix + "_" + strings.ToUpper(key)); ok {
			return true
		}
	}
	return false
}

func setScalar(fv reflect.Value, s string) error {
	if fv.Kind() == reflect.Pointer {
		p := reflect.New(fv.Type().Elem())
		if err := setScalar(p.Elem(), s); err != nil {
			return err
		}
		fv.Set(p)
		return nil
	}
	switch fv.Type() {
	case durationType:
		d, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		fv.SetInt(int64(d))
		return nil
	case byteSizeType:
		b, err := ParseByteSize(s)
		if err != nil {
			return err
		}
		fv.SetInt(int64(b))
		return nil
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(s)
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Float64:
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		fv.SetFloat(n)
	case reflect.Slice:
		if fv.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("lists of %s are not settable from the environment", fv.Type().Elem())
		}
		var out []string
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		fv.Set(reflect.ValueOf(out))
	case reflect.Map:
		if fv.Type().Key().Kind() != reflect.String || fv.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("maps of %s are not settable from the environment", fv.Type().Elem())
		}
		out := map[string]string{}
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			k, v, ok := strings.Cut(p, "=")
			if !ok {
				return fmt.Errorf("want key=value pairs, comma-separated")
			}
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		fv.Set(reflect.ValueOf(out))
	default:
		return fmt.Errorf("not settable from the environment")
	}
	return nil
}

// readFiles fills every field tagged file:"<key>_file" from the file its sibling names.
// Setting both the value and the file is an error. Relative paths are relative to the
// config file's directory.
func readFiles(c *Config, baseDir string) error {
	return filesStruct(reflect.ValueOf(c).Elem(), baseDir, "")
}

func filesStruct(v reflect.Value, baseDir, path string) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		key := strings.Split(f.Tag.Get("yaml"), ",")[0]
		fv := v.Field(i)
		switch {
		case fv.Kind() == reflect.Struct && fv.Type() != durationType:
			if err := filesStruct(fv, baseDir, path+key+"."); err != nil {
				return err
			}
			continue
		case fv.Kind() == reflect.Pointer && !fv.IsNil() && fv.Elem().Kind() == reflect.Struct:
			if err := filesStruct(fv.Elem(), baseDir, path+key+"."); err != nil {
				return err
			}
			continue
		case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.Struct:
			continue
		}
		fileKey := f.Tag.Get("file")
		if fileKey == "" {
			continue
		}
		var fileVal string
		for j := 0; j < t.NumField(); j++ {
			if strings.Split(t.Field(j).Tag.Get("yaml"), ",")[0] == fileKey {
				fileVal = v.Field(j).String()
			}
		}
		if fileVal == "" {
			continue
		}
		if fv.String() != "" {
			return fmt.Errorf("%s%s and %s%s: set one, not both", path, key, path, fileKey)
		}
		if !filepath.IsAbs(fileVal) {
			fileVal = filepath.Join(baseDir, fileVal)
		}
		b, err := os.ReadFile(fileVal)
		if err != nil {
			return fmt.Errorf("%s%s: %w", path, fileKey, err)
		}
		fv.SetString(strings.TrimSpace(string(b)))
	}
	return nil
}

// ByteSize is a size in bytes, written as 1048576, "64MiB", "10MB" or "1GiB".
type ByteSize int64

func (b *ByteSize) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseByteSize(n.Value)
	if err != nil {
		return err
	}
	*b = v
	return nil
}

var sizeUnits = []struct {
	suffix string
	mult   int64
}{
	{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"TiB", 1 << 40},
	{"KB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12},
	{"K", 1 << 10}, {"M", 1 << 20}, {"G", 1 << 30}, {"B", 1},
}

// ParseByteSize parses a size such as "64MiB".
func ParseByteSize(s string) (ByteSize, error) {
	s = strings.TrimSpace(s)
	mult := int64(1)
	for _, u := range sizeUnits {
		if strings.HasSuffix(s, u.suffix) {
			mult = u.mult
			s = strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			break
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return ByteSize(n * float64(mult)), nil
}
