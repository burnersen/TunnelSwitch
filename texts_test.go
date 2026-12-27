// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// usedTexts collects every text the user can see: the arguments of T and
// userError in the program, t(...) and data-t in the page.
func usedTexts(t *testing.T) map[string]string {
	t.Helper()
	used := map[string]string{}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	literal := func(where string, e ast.Expr) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		if s != "" {
			used[s] = where
		}
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch f2 := call.Fun.(type) {
			case *ast.Ident:
				if f2.Name == "userError" {
					for _, a := range call.Args[1:3] {
						if _, plain := a.(*ast.BasicLit); !plain {
							t.Errorf("%s: userError with a text that is not literal", f.Name())
						}
						literal(f.Name(), a)
					}
				}
			case *ast.SelectorExpr:
				if f2.Sel.Name == "T" && len(call.Args) == 1 {
					literal(f.Name(), call.Args[0])
				}
			}
			return true
		})
	}
	page := func(name, pattern string) {
		raw, err := uiFiles.ReadFile("ui/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(string(raw), -1) {
			s, err := strconv.Unquote(m[1])
			if err != nil {
				t.Fatalf("%s: %s", name, m[1])
			}
			used[s] = name
		}
	}
	page("app.js", `\bt\(("(?:[^"\\]|\\.)*")`)
	page("index.html", `data-t=("[^"]*")`)
	return used
}

func TestEveryTextIsTranslated(t *testing.T) {
	german, err := readGerman()
	if err != nil {
		t.Fatal(err)
	}
	used := usedTexts(t)
	if len(used) < 200 {
		t.Fatalf("only %d texts found, the search is broken", len(used))
	}
	// The choice between two texts inside t(...) is not seen by the pattern.
	raw, _ := uiFiles.ReadFile("ui/app.js") // read above already
	if regexp.MustCompile(`\bt\([^"\s)][^)]*\?`).Match(raw) {
		t.Error("app.js: t(a ? b : c) hides texts from this test")
	}
	holes := regexp.MustCompile(`%[a-z]|\{\w+\}`)
	for text, where := range used {
		de, ok := german[text]
		if !ok {
			t.Errorf("%s: no German for %q", where, text)
			continue
		}
		if a, b := holes.FindAllString(text, -1), holes.FindAllString(de, -1); strings.Join(a, "") != strings.Join(b, "") {
			t.Errorf("%q: other arguments in German: %v, %v", text, a, b)
		}
	}
	for text, de := range german {
		if _, ok := used[text]; !ok {
			t.Errorf("i18n.js: %q is used nowhere", text)
		}
		if strings.ContainsAny(text+de, "\u2013\u2014") {
			t.Errorf("a dash in %q", text)
		}
	}
}

func TestTranslator(t *testing.T) {
	err := userError(nil, "No answer from %s", "Try again.", "x")
	if got := errorText(translator{langDE}, err); got != "Keine Antwort von x. Versuch es noch mal." {
		t.Error(got)
	}
	if got := errorText(translator{langEN}, err); got != "No answer from x. Try again." {
		t.Error(got)
	}
}
