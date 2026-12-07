package gjson

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func TestBoolCompatibility(t *testing.T) {
	check := func(s string) {
		t.Helper()
		want, _ := strconv.ParseBool(strings.ToLower(s))
		got := (Result{Type: String, Str: s}).Bool()

		if got != want {
			t.Fatalf("Bool(%q) = %v, want %v", s, got, want)
		}
	}

	for _, s := range []string{"", "0", "1", "true", "false", "yes", " true", "true ", "\xff", "tr\x00e"} {
		check(s)
	}

	for _, s := range []string{"t", "f", "true", "false"} {
		for mask := range 1 << len(s) {
			value := []byte(s)

			for i := range value {
				if mask&(1<<i) != 0 {
					value[i] -= 'a' - 'A'
				}
			}

			check(string(value))
		}
	}

	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !strings.ContainsRune("true", unicode.ToLower(r)) {
			continue
		}

		for i := range len("true") {
			check("true"[:i] + string(r) + "true"[i+1:])
		}
	}
}

func TestProjectionMetadata(t *testing.T) {
	doc := `{"items":[{"id":1},{"skip":0},{"id":null},{"id":"x"}]}`
	r := Get(doc, "items.#.id")

	if r.Raw != `[1,null,"x"]` || !reflect.DeepEqual(r.Indexes, []int{16, 36, 48}) {
		t.Fatalf("unexpected projection: %#v", r)
	}

	for _, doc := range []string{"[]", `[{},{}]`} {
		r := Get(doc, "#.id")

		if r.Raw != "[]" || r.Indexes == nil || len(r.Indexes) != 0 {
			t.Fatalf("empty projection changed: %#v", r)
		}
	}
}

func TestNumericQueryCompatibility(t *testing.T) {
	doc := `[{"id":1},{"id":"2"},{"id":2},{"id":null},{"id":3}]`

	for _, tc := range []struct{ path, want string }{
		{`#(id>=2)#.id`, `["2",2,3]`},
		{`#(id>invalid)#.id`, `[1,2,3]`},
		{`#(id>1e999)#.id`, `["2"]`},
		{`#(id!=NaN)#.id`, `[1,"2",2,3]`},
		{`#(id=~true)#.id`, `[1,2,3]`},
		{`#(id>=2).id`, `"2"`},
	} {
		if got := Get(doc, tc.path); got.Raw != tc.want {
			t.Errorf("%s: got %s, want %s", tc.path, got.Raw, tc.want)
		}
	}
}

func TestEmptyQueryAllAllocations(t *testing.T) {
	const doc = `[{"id":1},{"id":2}]`

	for _, path := range []string{"#(id>2)#.id", "#(id>=1)#.missing"} {
		t.Run(path, func(t *testing.T) {
			if n := testing.AllocsPerRun(100, func() { benchmarkResult = Get(doc, path) }); n != 0 {
				t.Errorf("got %g allocations, want zero", n)
			}

			if want := (Result{Type: JSON, Raw: "[]"}); !reflect.DeepEqual(benchmarkResult, want) {
				t.Fatalf("got %#v, want %#v", benchmarkResult, want)
			}
		})
	}
}

func TestGetBytesOwnershipAfterDecode(t *testing.T) {
	for _, tc := range []struct{ doc, path string }{
		{``, "v"},
		{`{}`, "v"},
		{`{"v":""}`, "v"},
		{`{"v":null}`, "v"},
		{`{"v":false}`, "v"},
		{`{"v":123}`, "v"},
		{`{"v":{"nested":true}}`, "v"},
		{`{"v":"plain"}`, "v"},
		{`{"v":"hello\nworld"}`, "v"},
		{`{"v":"\ud83d\ude00"}`, "v"},
		{`{"v":"` + strings.Repeat("abc", 100) + `\n"}`, "v"},
		{`{"v":"plain"}`, "@this|v"},
		{`["plain","hello\nworld"]`, "@reverse|0"},
		{`["hello\nworld","plain"]`, "@reverse|0"},
		{`[{"id":"plain"},{"id":"hello\nworld"}]`, "#(id!=null)#.id"},
		{`{}`, `!"static"`},
	} {
		data := []byte(tc.doc)
		want := Get(tc.doc, tc.path)
		got := GetBytes(data, tc.path)
		clear(data)

		if !reflect.DeepEqual(got, want) {
			t.Fatalf("input mutation changed %s result: got %#v, want %#v", tc.path, got, want)
		}
	}
}

func TestLongEscapeOutputs(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{strings.Repeat(`\u0041`, 128), strings.Repeat("A", 128)},
		{`\z` + strings.Repeat("a", 128), ""},
		{`a\z` + strings.Repeat("b", 128), "a"},
		{strings.Repeat("a", 128) + `\ud800`, strings.Repeat("a", 128) + "�"},
	} {
		if got := unescape(tc.input); got != tc.want {
			t.Fatalf("unescape(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestZeroAllocationPaths(t *testing.T) {
	checks := map[string]func(){
		"single escape": func() { benchmarkResult = Get(`{"v":"\n"}`, "v") },
		"unicode ascii": func() { benchmarkResult = Get(`{"v":"\u0041"}`, "v") },
		"lookup":        func() { benchmarkResult = Get(`{"v":"plain"}`, "v") },
		"bool mixed":    func() { benchmarkBool = (Result{Type: String, Str: "TrUe"}).Bool() },
		"bool invalid":  func() { benchmarkBool = (Result{Type: String, Str: "invalid"}).Bool() },
		"iteration": func() {
			Parse(`[1,2,3]`).ForEach(func(_, value Result) bool {
				benchmarkResult = value
				return true
			})
		},
	}

	for name, run := range checks {
		t.Run(name, func(t *testing.T) {
			if n := testing.AllocsPerRun(100, run); n != 0 {
				t.Fatalf("got %g allocations, want zero", n)
			}
		})
	}
}

func TestGetBytesLiteralAllocations(t *testing.T) {
	const doc = `{"true":true,"false":false,"null":null,"zero":0,"digit":7,"nine":9}`

	for _, path := range []string{"true", "false", "null", "zero", "digit", "nine"} {
		t.Run(path, func(t *testing.T) {
			data := []byte(doc)

			if n := testing.AllocsPerRun(100, func() { benchmarkResult = GetBytes(data, path) }); n != 0 {
				t.Errorf("got %g allocations, want zero", n)
			}

			clear(data)
			if want := Get(doc, path); !reflect.DeepEqual(benchmarkResult, want) {
				t.Fatalf("after clearing input: got %#v, want %#v", benchmarkResult, want)
			}
		})
	}
}

func FuzzBoolCompatibility(f *testing.F) {
	for _, s := range []string{"", "TrUe", "FALSE", "1", "0", "invalid", "\xff"} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		want, _ := strconv.ParseBool(strings.ToLower(s))

		if got := (Result{Type: String, Str: s}).Bool(); got != want {
			t.Fatalf("Bool(%q) = %v, want %v", s, got, want)
		}
	})
}

func FuzzStringDecode(f *testing.F) {
	for _, s := range []string{"", "plain", "a\nb", "😀", "\x00\xff", strings.Repeat("long", 50)} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		encoded, err := json.Marshal(s)

		if err != nil {
			t.Fatal(err)
		}

		var want string

		if err := json.Unmarshal(encoded, &want); err != nil {
			t.Fatal(err)
		}

		got := ParseBytes(encoded)
		clear(encoded)

		if got.Str != want {
			t.Fatalf("decoded %q, want %q", got.Str, want)
		}
	})
}

func TestModernUnsafeConversions(t *testing.T) {
	for _, data := range [][]byte{nil, {}, make([]byte, 0, 8), []byte("hello"), {0, 255, 128}} {
		got := bytesString(data)
		if got != string(data) {
			t.Fatalf("bytesString(%v) = %q", data, got)
		}

		view := stringBytes(got)
		if string(view) != got || len(view) != len(got) || cap(view) != len(got) {
			t.Fatalf("stringBytes(%q) = %v (len %d, cap %d)", got, view, len(view), cap(view))
		}

		if result := GetBytes(data, "v"); !reflect.DeepEqual(result, Result{}) {
			t.Fatalf("unexpected result: %#v", result)
		}
	}
}
