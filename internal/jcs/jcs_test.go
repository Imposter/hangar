// SPDX-License-Identifier: MIT

package jcs

import (
	"math"
	"testing"
)

func TestTransform(t *testing.T) {
	cases := map[string]string{
		`{"b":1, "a": [true, null, "x"]}`: `{"a":[true,null,"x"],"b":1}`,
		// RFC 8785 section 3.2.3: sorting by UTF-16 code units.
		`{"\u20ac":"Euro Sign","\r":"Carriage Return","\ufb33":"Hebrew Letter Dalet With Dagesh","1":"One","\ud83d\ude00":"Emoji: Grinning Face","\u0080":"Control","\u00f6":"Latin Small Letter O With Diaeresis"}`: "{\"\\r\":\"Carriage Return\",\"1\":\"One\",\"\u0080\":\"Control\",\"ö\":\"Latin Small Letter O With Diaeresis\",\"€\":\"Euro Sign\",\"😀\":\"Emoji: Grinning Face\",\"\ufb33\":\"Hebrew Letter Dalet With Dagesh\"}",
		// RFC 8785 section 3.2.2 example.
		`{"numbers": [333333333.33333329, 1E30, 4.50, 2e-3, 0.000000000000000000000000001], "string": "\u20ac$\u000F\u000aA'\u0042\u0022\u005c\\\"\/", "literals": [null, true, false]}`: `{"literals":[null,true,false],"numbers":[333333333.3333333,1e+30,4.5,0.002,1e-27],"string":"€$\u000f\nA'B\"\\\\\"/"}`,
		`"<&>\u2028"`: "\"<&>\u2028\"",
	}
	for in, want := range cases {
		got, err := Transform([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if string(got) != want {
			t.Errorf("Transform(%s)\n got %s\nwant %s", in, got, want)
		}
	}
	if _, err := Transform([]byte(`{} {}`)); err == nil {
		t.Error("trailing data accepted")
	}
}

func TestFormatNumber(t *testing.T) {
	cases := map[float64]string{
		0: "0", math.Copysign(0, -1): "0", 1: "1", -1: "-1", 1.5: "1.5", 100: "100",
		1e21: "1e+21", 1e20: "100000000000000000000", 123456789012345680000: "123456789012345680000",
		0.000001: "0.000001", 1e-7: "1e-7", 5e-324: "5e-324", 1.7976931348623157e308: "1.7976931348623157e+308",
		9007199254740991: "9007199254740991", 1512731: "1512731", 0.1: "0.1",
	}
	for f, want := range cases {
		got, err := FormatNumber(f)
		if err != nil || got != want {
			t.Errorf("FormatNumber(%v) = %q, %v; want %q", f, got, err, want)
		}
	}
	if _, err := FormatNumber(math.NaN()); err == nil {
		t.Error("NaN accepted")
	}
}
