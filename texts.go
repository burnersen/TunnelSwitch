// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Languages. Source texts are English; the German line of each one is in
// ui/i18n.js, one table for the page and the program, so nothing is
// translated twice.
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

//go:embed ui
var uiFiles embed.FS

const (
	langAuto = "auto"
	langEN   = "en"
	langDE   = "de"
)

// translator gives texts in one language.
type translator struct{ lang string }

// T is text in the language of tr. A text without a German line stays
// English instead of disappearing.
func (tr translator) T(text string) string {
	if tr.lang != langDE {
		return text
	}
	if de, ok := germanTexts()[text]; ok {
		return de
	}
	return text
}

// translatorFor turns the setting into a language: "auto" is the language
// of Windows.
func translatorFor(setting string) translator {
	switch setting {
	case langEN, langDE:
		return translator{setting}
	default:
		return translator{systemLanguage()}
	}
}

var germanTexts = sync.OnceValue(func() map[string]string {
	table, err := readGerman()
	if err != nil {
		return nil // TestEveryTextIsTranslated keeps a broken table out of a release
	}
	return table
})

// readGerman reads the table between the two markers in ui/i18n.js. Every
// line there is "English": "German",
func readGerman() (map[string]string, error) {
	raw, err := uiFiles.ReadFile("ui/i18n.js")
	if err != nil {
		return nil, err
	}
	_, rest, ok1 := strings.Cut(string(raw), "/* german begin */")
	body, _, ok2 := strings.Cut(rest, "/* german end */")
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("i18n.js lacks the markers of the german table")
	}
	table := map[string]string{}
	for i, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		var pair map[string]string
		if err := json.Unmarshal([]byte("{"+strings.TrimSuffix(line, ",")+"}"), &pair); err != nil {
			return nil, fmt.Errorf("i18n.js: line %d of the german table is not \"English\": \"German\",: %s", i, line)
		}
		for k, v := range pair {
			if _, twice := table[k]; twice {
				return nil, fmt.Errorf("i18n.js: %q is there twice", k)
			}
			table[k] = v
		}
	}
	return table, nil
}
