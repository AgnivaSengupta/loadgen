package tmpl

import (
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func ctx() *Ctx {
	return &Ctx{Rand: rand.New(rand.NewPCG(1, 2)), Seq: 42,
		Vars: map[string]string{"token": "abc"}, Data: map[string]string{"email": "a@b.c"}}
}

func TestRender(t *testing.T) {
	c := ctx()
	tp := MustCompile(`/u/{{seq}}?t={{var.token}}&e={{ data.email }}`)
	if got := tp.Render(c); got != "/u/42?t=abc&e=a@b.c" {
		t.Fatalf("got %q", got)
	}
	if !MustCompile("plain").Static() || MustCompile("{{uuid}}").Static() {
		t.Fatal("static detection wrong")
	}
}

func TestRandomFunctions(t *testing.T) {
	c := ctx()
	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	u := MustCompile("{{uuid}}")
	ri := MustCompile("{{randInt 5 7}}")
	rs := MustCompile("{{randString 12}}")
	rc := MustCompile("{{randChoice a b}}")
	for i := 0; i < 1000; i++ {
		if s := u.Render(c); !uuidRe.MatchString(s) {
			t.Fatalf("bad uuid %q", s)
		}
		n, _ := strconv.Atoi(ri.Render(c))
		if n < 5 || n > 7 {
			t.Fatalf("randInt out of range: %d", n)
		}
		if len(rs.Render(c)) != 12 {
			t.Fatal("randString length")
		}
		if s := rc.Render(c); s != "a" && s != "b" {
			t.Fatalf("randChoice %q", s)
		}
	}
}

func TestCompileErrors(t *testing.T) {
	for _, src := range []string{"{{nope}}", "{{randInt 5 1}}", "{{uuid", "{{randString}}", "{{}}"} {
		if _, err := Compile(src); err == nil {
			t.Errorf("expected error for %q", src)
		}
	}
}

func TestExtract(t *testing.T) {
	dec := json.NewDecoder(strings.NewReader(`{"access_token":"t1","user":{"id":12345678901234567,"tags":["x","y"],"ok":true},"items":[{"id":7}]}`))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"$.access_token":    "t1",
		"user.id":           "12345678901234567", // no float rounding
		"$.user.tags[1]":    "y",
		"$.user.tags[-1]":   "y",
		"$.user.ok":         "true",
		"$.items[0].id":     "7",
		`$["access_token"]`: "t1",
		"$.user.tags":       `["x","y"]`,
	}
	for path, want := range cases {
		p, err := ParsePath(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		got, err := p.Lookup(doc)
		if err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", path, got, err, want)
		}
	}
	p, _ := ParsePath("$.user.missing")
	if _, err := p.Lookup(doc); err == nil {
		t.Error("expected error for missing key")
	}
}
