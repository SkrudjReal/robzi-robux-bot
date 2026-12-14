package bot

import "testing"

func BenchmarkCommand(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		cmd, args := parseCommand("/help@demo with arguments", "demo")
		if cmd == "" || args != "with arguments" {
			b.Fatal(cmd, args)
		}
	}
}

func TestCommandWhitespace(t *testing.T) {
	for _, tc := range []struct{ input, prefix, command, args string }{
		{"/help@demo with arguments", "demo", "help", "with arguments"},
		{"/help@other", "demo", "", ""},
		{"/START@DeMo\npayload here", "demo", "start", "payload here"},
		{"/ai\tтест", "demo", "ai", "тест"},
		{"/help", "demo", "help", ""},
		{"hello", "demo", "", ""},
	} {
		cmd, args := parseCommand(tc.input, tc.prefix)
		if cmd != tc.command || args != tc.args {
			t.Errorf("%q: got %q %q", tc.input, cmd, args)
		}
	}
}
