package cli

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "без аргументов", args: []string{}, wantCode: ExitOK, wantStdout: "gir"},
		{name: "версия", args: []string{"--version"}, wantCode: ExitOK, wantStdout: "1.2.3"},
		{name: "неизвестная команда", args: []string{"nope"}, wantCode: ExitUsage, wantStderr: "nope"},
		{name: "неизвестный флаг", args: []string{"--nope"}, wantCode: ExitUsage, wantStderr: "nope"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run("1.2.3", tt.args, &stdout, &stderr)

			if code != tt.wantCode {
				t.Errorf("код = %d, ожидался %d", code, tt.wantCode)
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, нет %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, нет %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{nil, ExitOK},
		{fmt.Errorf("sync: %w", ErrRepoFailed), ExitFailed},
		{errors.New("плохой конфиг"), ExitUsage},
	}

	for _, tt := range tests {
		if got := exitCode(tt.err); got != tt.want {
			t.Errorf("exitCode(%v) = %d, ожидался %d", tt.err, got, tt.want)
		}
	}
}
