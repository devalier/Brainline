package server

import (
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/devalier/brainline/internal/engine"
	"github.com/devalier/brainline/internal/store"
)

var update = flag.Bool("update", false, "write ui/src/types.ts")

// The screen's types are generated from the Go types, so they can't drift apart.
// Run: go test ./internal/server -run TestTypes -update
func TestTypes(t *testing.T) {
	seen, out := map[string]bool{}, []string{"// Generated from the Go types. To update: go test ./internal/server -run TestTypes -update\n"}
	var name func(reflect.Type) string
	name = func(x reflect.Type) string {
		switch x.Kind() {
		case reflect.Pointer:
			return name(x.Elem())
		case reflect.String:
			return "string"
		case reflect.Bool:
			return "boolean"
		case reflect.Array:
			return "[number, number]"
		case reflect.Slice:
			if x.Elem().Kind() == reflect.Uint8 {
				return "any"
			}
			return name(x.Elem()) + "[]"
		case reflect.Map:
			return "Record<string, " + name(x.Elem()) + ">"
		case reflect.Struct:
			n := x.Name()
			if !seen[n] {
				seen[n] = true
				var b strings.Builder
				b.WriteString("export interface " + n + " {\n")
				for i := range x.NumField() {
					b.WriteString("  " + strings.Split(x.Field(i).Tag.Get("json"), ",")[0] + ": " + name(x.Field(i).Type) + "\n")
				}
				out = append(out, b.String()+"}\n")
			}
			return n
		}
		return "number"
	}
	for _, v := range []any{State{}, engine.RunDetail{}, engine.File{}, store.Event{}} {
		name(reflect.TypeOf(v))
	}
	got, file := strings.Join(out, "\n"), "../../ui/src/types.ts"
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != got {
		t.Fatal("ui/src/types.ts is out of date; run this test with -update")
	}
}
