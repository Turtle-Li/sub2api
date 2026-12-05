package main

import (
	"bytes"
	"testing"
)

func TestIsFeishuNotifyInvocation(t *testing.T) {
	tests := []struct {
		argv0 string
		want  bool
	}{
		{argv0: "/app/sub2api-feishu-notify", want: true},
		{argv0: "sub2api-feishu-notify", want: true},
		{argv0: "./sub2api-feishu-notify", want: true},
		{argv0: "/app/sub2api", want: false},
		{argv0: "sub2api", want: false},
		{argv0: "/app/sub2api-feishu-notify-other", want: false},
	}
	for _, tc := range tests {
		if got := isFeishuNotifyInvocation(tc.argv0); got != tc.want {
			t.Errorf("isFeishuNotifyInvocation(%q) = %v, want %v", tc.argv0, got, tc.want)
		}
	}
}

func TestRunFeishuNotifyCLIRejectsInvalidArgs(t *testing.T) {
	cases := [][]string{
		{},
		{"--unknown-flag"},
		{"--test-notification", "extra"},
	}
	for _, args := range cases {
		var buf bytes.Buffer
		if code := runFeishuNotifyCLI(args, &buf); code != 2 {
			t.Errorf("runFeishuNotifyCLI(%v) = %d, want 2", args, code)
		}
	}
}
