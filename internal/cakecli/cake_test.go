package cakecli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveDataDir(t *testing.T) {
	t.Setenv("CAKE_DATA_DIR", "")
	want := filepath.Join(t.TempDir(), "data")
	got, err := ResolveDataDir(want)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("ResolveDataDir(%q) = %q", want, got)
	}

	t.Setenv("CAKE_DATA_DIR", want)
	got, err = ResolveDataDir("")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("ResolveDataDir from env = %q, want %q", got, want)
	}
}

func TestResolveDataDirDefaultHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the default data path uses HOME on Unix")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CAKE_DATA_DIR", "")
	got, err := ResolveDataDir("")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "share", "cake")
	if got != want {
		t.Fatalf("ResolveDataDir(default) = %q, want %q", got, want)
	}
	got, err = ResolveDataDir("relative-data")
	if err != nil {
		t.Fatal(err)
	}
	want, err = filepath.Abs("relative-data")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("ResolveDataDir(relative) = %q, want %q", got, want)
	}
}

func TestResolveCacheDir(t *testing.T) {
	t.Setenv("CAKE_DATA_DIR", "")
	dataDir := filepath.Join(t.TempDir(), "data")
	got, err := ResolveCacheDir(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	if got != dataDir {
		t.Fatalf("ResolveCacheDir(configured) = %q, want %q", got, dataDir)
	}

	t.Setenv("CAKE_DATA_DIR", dataDir)
	got, err = ResolveCacheDir(dataDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if got != dataDir {
		t.Fatalf("ResolveCacheDir(CAKE_DATA_DIR) = %q, want %q", got, dataDir)
	}
	t.Setenv("CAKE_DATA_DIR", "")

	if runtime.GOOS == "windows" {
		t.Skip("the default cache path uses HOME on Unix")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err = ResolveCacheDir(dataDir, false)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".cache", "cake")
	if got != want {
		t.Fatalf("ResolveCacheDir(default) = %q, want %q", got, want)
	}
}

func TestValidSessionID(t *testing.T) {
	if !ValidSessionID("01234567-89ab-4cde-8f01-23456789abcd") {
		t.Fatal("valid UUID was rejected")
	}
	for _, id := range []string{"", "..", "../01234567-89ab-4cde-8f01-23456789abcd", "01234567-89AB-4cde-8f01-23456789abcd"} {
		if ValidSessionID(id) {
			t.Errorf("ValidSessionID(%q) = true, want false", id)
		}
	}
}

func TestUsageParsesCachedTokens(t *testing.T) {
	raw := []byte(`{"input_tokens":500,"input_tokens_details":{"cached_tokens":321,"cache_write_tokens":12},"output_tokens":50,"total_tokens":550}`)
	var usage Usage
	if err := json.Unmarshal(raw, &usage); err != nil {
		t.Fatal(err)
	}
	if usage.InputTokensDetails.CachedTokens != 321 || usage.InputTokensDetails.CacheWriteTokens != 12 {
		t.Fatalf("cached usage = %+v", usage.InputTokensDetails)
	}
}

func TestResolveBinaryWithPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cake")
	got, err := ResolveBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("ResolveBinary(%q) = %q", path, got)
	}
}

func TestResolveBinaryPrefersOverrideAndEnvironment(t *testing.T) {
	override := writeExecutable(t)
	envPath := writeExecutable(t)
	t.Setenv("CAKE_BIN", envPath)
	got, err := ResolveBinary("")
	if err != nil {
		t.Fatal(err)
	}
	if got != envPath {
		t.Fatalf("ResolveBinary(env) = %q, want %q", got, envPath)
	}
	got, err = ResolveBinary(override)
	if err != nil {
		t.Fatal(err)
	}
	if got != override {
		t.Fatalf("ResolveBinary(override) = %q, want %q", got, override)
	}
}

func writeExecutable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveBinaryFromPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable lookup")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cake-test")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAKE_BIN", "")
	t.Setenv("PATH", dir)
	got, err := ResolveBinary("cake-test")
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("ResolveBinary from PATH = %q, want %q", got, path)
	}
}

func TestCapBufferKeepsTheHeadAndMarksOverflow(t *testing.T) {
	buffer := &capBuffer{limit: 5}
	if _, err := buffer.Write([]byte("abcdefghij")); err != nil {
		t.Fatal(err)
	}
	if !buffer.overflow {
		t.Fatal("overflow = false, want true")
	}
	if got := buffer.String(); got != "abcde" {
		t.Fatalf("buffer = %q, want the head", got)
	}
}

func TestTailBufferKeepsTheTail(t *testing.T) {
	buffer := &tailBuffer{limit: 5}
	if _, err := buffer.Write([]byte("abcdefghij")); err != nil {
		t.Fatal(err)
	}
	if got := buffer.String(); got != "fghij" {
		t.Fatalf("buffer = %q, want the tail", got)
	}
}

func TestEnvironmentWithReplacesDuplicates(t *testing.T) {
	t.Setenv("CAKE_SUGGEST_TEST_VALUE", "old")
	t.Setenv("CAKE_SUGGEST_TEST_OTHER", "old")
	env := environmentWith(
		"CAKE_SUGGEST_TEST_VALUE", "new",
		"CAKE_SUGGEST_TEST_OTHER", "other",
	)
	found := map[string]int{}
	for _, entry := range env {
		for _, key := range []string{"CAKE_SUGGEST_TEST_VALUE", "CAKE_SUGGEST_TEST_OTHER"} {
			if strings.HasPrefix(entry, key+"=") {
				found[key]++
			}
		}
	}
	if found["CAKE_SUGGEST_TEST_VALUE"] != 1 || found["CAKE_SUGGEST_TEST_OTHER"] != 1 {
		t.Fatalf("found %v, want one entry for each key", found)
	}
	for _, want := range []string{
		"CAKE_SUGGEST_TEST_VALUE=new",
		"CAKE_SUGGEST_TEST_OTHER=other",
	} {
		if !contains(env, want) {
			t.Fatalf("environment is missing %q", want)
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
