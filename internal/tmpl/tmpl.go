// Package tmpl compiles the small {{ ... }} template language used in URLs,
// headers and bodies. Templates are parsed once at startup; rendering is a
// walk over pre-built parts with no parsing on the hot path.
package tmpl

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"
)

// Ctx carries per-iteration state. Rand is owned by one goroutine.
type Ctx struct {
	Rand *rand.Rand
	Seq  uint64
	Vars map[string]string // values extracted from earlier responses in the flow
	Data map[string]string // current row of the CSV data file
}

type part struct {
	lit string
	fn  func(c *Ctx, b *strings.Builder)
}

type Template struct {
	src    string
	parts  []part
	static bool
}

// Funcs lists the supported template expressions (for help output).
var Funcs = []string{
	"{{uuid}}", "{{seq}}", "{{now}}", "{{timestamp}}",
	"{{randInt MIN MAX}}", "{{randString N}}", "{{randChoice A B C}}",
	"{{var.NAME}}", "{{data.COLUMN}}", "{{env.NAME}}",
}

func Compile(src string) (*Template, error) {
	t := &Template{src: src, static: true}
	rest := src
	for rest != "" {
		i := strings.Index(rest, "{{")
		if i < 0 {
			t.parts = append(t.parts, part{lit: rest})
			break
		}
		if i > 0 {
			t.parts = append(t.parts, part{lit: rest[:i]})
		}
		j := strings.Index(rest[i+2:], "}}")
		if j < 0 {
			return nil, fmt.Errorf("unclosed {{ in %q", src)
		}
		fn, err := compileExpr(strings.TrimSpace(rest[i+2 : i+2+j]))
		if err != nil {
			return nil, fmt.Errorf("in %q: %w", src, err)
		}
		t.parts = append(t.parts, part{fn: fn})
		t.static = false
		rest = rest[i+2+j+2:]
	}
	return t, nil
}

func MustCompile(src string) *Template {
	t, err := Compile(src)
	if err != nil {
		panic(err)
	}
	return t
}

func (t *Template) Static() bool   { return t == nil || t.static }
func (t *Template) String() string { return t.src }

func (t *Template) Render(c *Ctx) string {
	if t == nil || len(t.parts) == 0 {
		return ""
	}
	if t.static {
		return t.src
	}
	var b strings.Builder
	b.Grow(len(t.src) + 16)
	for _, p := range t.parts {
		if p.fn != nil {
			p.fn(c, &b)
		} else {
			b.WriteString(p.lit)
		}
	}
	return b.String()
}

func compileExpr(expr string) (func(*Ctx, *strings.Builder), error) {
	f := strings.Fields(expr)
	if len(f) == 0 {
		return nil, fmt.Errorf("empty {{}}")
	}
	name, args := f[0], f[1:]
	want := func(n int) error {
		if len(args) != n {
			return fmt.Errorf("%s takes %d argument(s), got %d", name, n, len(args))
		}
		return nil
	}

	switch {
	case strings.HasPrefix(name, "var."):
		key := name[4:]
		return func(c *Ctx, b *strings.Builder) { b.WriteString(c.Vars[key]) }, want(0)
	case strings.HasPrefix(name, "data."):
		key := name[5:]
		return func(c *Ctx, b *strings.Builder) { b.WriteString(c.Data[key]) }, want(0)
	case strings.HasPrefix(name, "env."):
		val := os.Getenv(name[4:]) // resolved once at compile time
		return func(_ *Ctx, b *strings.Builder) { b.WriteString(val) }, want(0)
	}

	switch name {
	case "uuid":
		return func(c *Ctx, b *strings.Builder) { writeUUID(c.Rand, b) }, want(0)
	case "seq":
		return func(c *Ctx, b *strings.Builder) { b.WriteString(strconv.FormatUint(c.Seq, 10)) }, want(0)
	case "now":
		return func(_ *Ctx, b *strings.Builder) { b.WriteString(strconv.FormatInt(time.Now().UnixMilli(), 10)) }, want(0)
	case "timestamp":
		return func(_ *Ctx, b *strings.Builder) { b.WriteString(time.Now().UTC().Format(time.RFC3339Nano)) }, want(0)
	case "randInt":
		if err := want(2); err != nil {
			return nil, err
		}
		lo, err1 := strconv.ParseInt(args[0], 10, 64)
		hi, err2 := strconv.ParseInt(args[1], 10, 64)
		if err1 != nil || err2 != nil || lo > hi {
			return nil, fmt.Errorf("randInt needs two integers MIN <= MAX")
		}
		span := hi - lo + 1
		return func(c *Ctx, b *strings.Builder) {
			b.WriteString(strconv.FormatInt(lo+c.Rand.Int64N(span), 10))
		}, nil
	case "randString":
		if err := want(1); err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n <= 0 || n > 1<<16 {
			return nil, fmt.Errorf("randString needs a length between 1 and 65536")
		}
		const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
		return func(c *Ctx, b *strings.Builder) {
			for i := 0; i < n; i++ {
				b.WriteByte(alphabet[c.Rand.IntN(len(alphabet))])
			}
		}, nil
	case "randChoice":
		if len(args) == 0 {
			return nil, fmt.Errorf("randChoice needs at least one option")
		}
		opts := append([]string(nil), args...)
		return func(c *Ctx, b *strings.Builder) { b.WriteString(opts[c.Rand.IntN(len(opts))]) }, nil
	}
	return nil, fmt.Errorf("unknown template function %q (available: %s)", name, strings.Join(Funcs, ", "))
}

func writeUUID(r *rand.Rand, b *strings.Builder) {
	var u [16]byte
	binary.LittleEndian.PutUint64(u[:8], r.Uint64())
	binary.LittleEndian.PutUint64(u[8:], r.Uint64())
	u[6] = (u[6] & 0x0f) | 0x40 // version 4
	u[8] = (u[8] & 0x3f) | 0x80 // RFC 4122 variant
	var buf [36]byte
	hex.Encode(buf[0:8], u[0:4])
	buf[8] = '-'
	hex.Encode(buf[9:13], u[4:6])
	buf[13] = '-'
	hex.Encode(buf[14:18], u[6:8])
	buf[18] = '-'
	hex.Encode(buf[19:23], u[8:10])
	buf[23] = '-'
	hex.Encode(buf[24:], u[10:])
	b.Write(buf[:])
}
