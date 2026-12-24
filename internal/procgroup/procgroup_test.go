package procgroup

import (
	"strings"
	"testing"
)

func TestWindowsTaskkillArgs(t *testing.T) {
	t.Parallel()

	got := windowsTaskkillArgs(4242, false)
	want := []string{"/T", "/PID", "4242"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("windowsTaskkillArgs(force=false) = %v, want %v", got, want)
	}

	got = windowsTaskkillArgs(4242, true)
	want = []string{"/T", "/F", "/PID", "4242"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("windowsTaskkillArgs(force=true) = %v, want %v", got, want)
	}
}
