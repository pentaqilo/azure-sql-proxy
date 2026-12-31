package main

import (
	"errors"
	"strings"
	"testing"
)

func TestPrivateDNS(t *testing.T) {
	for _, tc := range []struct{ group, answer, want string }{
		{"rg", "192.168.42.17\n", "192.168.42.17"}, {"rg", "192.0.2.1", ""}, {"rg", "10.0.0.1\n10.0.0.2", ""}, {"rg", "", ""}, {"rg", "bad", ""}, {"rg", "127.0.0.1", ""}, {"rg", "error", ""}, {"", "10.0.0.2", ""}, {"rg1\nrg2", "10.0.0.2", ""},
	} {
		calls := 0
		got, err := lookupRecord("test.database.windows.net", func(args ...string) (string, error) {
			calls++
			if calls == 1 {
				return tc.group, nil
			}
			if !strings.Contains(strings.Join(args, " "), "--resource-group rg --zone-name privatelink.database.windows.net --name test --query") {
				t.Fatal(args)
			}
			if tc.answer == "error" {
				return "", errors.New("denied")
			}
			return tc.answer, nil
		})
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%v: %q, %v", tc, got, err)
		}
	}
}
