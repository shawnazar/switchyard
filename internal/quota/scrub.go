/*
Copyright 2026 The switchyard Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package quota

import (
	"fmt"
	"regexp"
)

// Patterns that must never appear in a fixture: credentials, personal data and
// account identifiers. Lint reports them; Scrub replaces them.
var (
	tokenRE   = regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]+|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+|gh[pousr]_[A-Za-z0-9]{20,}|[A-Za-z0-9_+/=-]{40,}`)
	emailRE   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}`)
	homeRE    = regexp.MustCompile(`/Users/[^/\s"]+|/home/[^/\s"]+|[A-Za-z]:\\{1,2}Users\\{1,2}[^\\\s"]+`)
	uuidRE    = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	placeUUID = regexp.MustCompile(`^00000000-0000-0000-0000-[0-9]{12}$`)
	okEmail   = regexp.MustCompile(`@example\.(com|org|net)$`)
	okHome    = "/home/agent"
)

// Lint returns a description of each forbidden string in a fixture.
func Lint(b []byte) []string {
	var found []string
	s := string(b)
	for _, m := range tokenRE.FindAllString(s, -1) {
		found = append(found, "token-shaped string "+short(m))
	}
	for _, m := range emailRE.FindAllString(s, -1) {
		if !okEmail.MatchString(m) {
			found = append(found, "email "+short(m))
		}
	}
	for _, m := range homeRE.FindAllString(s, -1) {
		if m != okHome {
			found = append(found, "home path "+short(m))
		}
	}
	for _, m := range uuidRE.FindAllString(s, -1) {
		if !placeUUID.MatchString(m) {
			found = append(found, "UUID (session or account id) "+short(m))
		}
	}
	return found
}

// Scrub replaces forbidden strings with placeholders. Each distinct UUID gets
// its own placeholder, so events that share an id still share one.
func Scrub(b []byte) []byte {
	s := string(b)
	ids := map[string]string{}
	s = uuidRE.ReplaceAllStringFunc(s, func(m string) string {
		if placeUUID.MatchString(m) {
			return m
		}
		if _, ok := ids[m]; !ok {
			ids[m] = fmt.Sprintf("00000000-0000-0000-0000-%012d", len(ids)+1)
		}
		return ids[m]
	})
	s = tokenRE.ReplaceAllString(s, "REPLACE_ME")
	s = emailRE.ReplaceAllStringFunc(s, func(m string) string {
		if okEmail.MatchString(m) {
			return m
		}
		return "user@example.com"
	})
	s = homeRE.ReplaceAllString(s, okHome)
	return []byte(s)
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12] + "..."
	}
	return s
}
