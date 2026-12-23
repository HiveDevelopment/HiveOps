package main

import (
	"strings"
	"testing"
)

func TestPasswordLine(t *testing.T) {
	for _, input := range []string{"", strings.Repeat("x", 2048)} {
		if _, err := passwordLine(strings.NewReader(input)); err == nil {
			t.Fatal("missing/oversized input accepted")
		}
	}
	got, err := passwordLine(strings.NewReader("  spaces café password  \r\nignored\n"))
	if err != nil || got != "  spaces café password  " {
		t.Fatal("password whitespace/Unicode changed", err)
	}
}
