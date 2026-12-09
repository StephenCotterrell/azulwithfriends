package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

func TestCoachSmokeLoopbackOnly(t *testing.T) {
	for _, dsn := range []string{
		"postgresql://127.0.0.1:5432/azul_dev?sslmode=disable",
		"postgres://localhostuser@[::1]/azul_dev",
		"postgresql:///azul_dev?host=/var/run/postgresql",
		"postgresql://localuser@/azul_dev?host=%2Ftmp%2Fpgsocket&port=55335&sslmode=disable",
	} {
		if !localSmokeDatabase(dsn) {
			t.Errorf("rejected explicit local database %q", dsn)
		}
	}
	for _, dsn := range []string{
		"postgresql://service.example/azul_dev", "postgresql:///azul_dev", "host=127.0.0.1 dbname=azul_dev",
		"postgresql://127.0.0.1,service.example/azul_dev",
		"postgresql://local@elsewhere.example,other@127.0.0.1/azul",
		"POSTGRESQL://127.0.0.1/azul",
		"postgresql://127.0.0.1/azul?host=elsewhere.example", "postgresql:///azul?host=%2Ftmp%2Fsock%2Cremote",
		"postgresql:///azul?host=relative", "postgresql:///azul?host=/tmp&host=/other",
		"postgresql://127.0.0.1/azul?hostaddr=203.0.113.10",
		"postgresql://127.0.0.1/azul?service=test", "postgresql://127.0.0.1/azul?servicefile=/tmp/service",
		"postgresql://127.0.0.1:123/azul?port=456", "postgresql://127.0.0.1/azul?port=5432%2C123",
		"postgresql://127.0.0.1", "postgresql://127.0.0.1/",
		"postgresql://user@127.0.0.1:0/azul", "https://127.0.0.1/azul",
	} {
		if localSmokeDatabase(dsn) {
			t.Errorf("accepted unsupported database %q", dsn)
		}
	}
	if !validSmokeOrigin("http://localhost:8080", "8080") || !validSmokeOrigin("http://127.0.0.1:4190", "4190") {
		t.Fatal("expected an exact supported loopback origin")
	}
	for _, origin := range []string{"https://azulwithfriends.com", "http://0.0.0.0:8080", "http://localhost:8081", "http://localhost:8080/path", "http://localhost.example:8080"} {
		if validSmokeOrigin(origin, "8080") {
			t.Errorf("accepted %q", origin)
		}
	}
	if validSmokeOrigin("http://localhost:0", "0") {
		t.Fatal("accepted ephemeral smoke port")
	}
}

func TestCoachSmokeRequestsFreshTerminalConfirmation(t *testing.T) {
	const challenge = "test-challenge"
	for _, input := range []string{"", "yes\n", "ARM previous-challenge\n", "ARM test-challenge", "ARM test-challenge with extra\n", "ARM test-challenge\n"} {
		var prompt bytes.Buffer
		tty := struct {
			io.Reader
			io.Writer
		}{strings.NewReader(input), &prompt}
		err := confirmSmoke(t.Context(), tty, challenge)
		if (err == nil) != (input == "ARM test-challenge\n") {
			t.Fatalf("confirmation %q returned %v", input, err)
		}
		if !strings.Contains(prompt.String(), "one OpenAI request") || !strings.Contains(prompt.String(), "ARM "+challenge) {
			t.Fatal("missing one-shot confirmation terms")
		}
	}
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := confirmSmoke(ctx, struct {
		io.Reader
		io.Writer
	}{r, io.Discard}, challenge); err != errNoSmokeGrant {
		t.Fatal("cancellation accepted")
	}
}

func TestCoachSmokeRejectsRedirectedInput(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	original := os.Stdin
	os.Stdin = read
	defer func() { os.Stdin = original }()
	t.Setenv("OPENAI_API_KEY", "synthetic-test-key")
	if err := armCoachSmoke(t.Context(), nil); err != errNoSmokeGrant {
		t.Fatal("piped input armed a key")
	}
}

func TestCoachSmokeRejectsServiceBeforeDatabaseOpen(t *testing.T) {
	for _, name := range []string{"PGSERVICE", "PGSERVICEFILE"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgresql://127.0.0.1:1/azul_dev")
			t.Setenv(name, "unsupported")
			err := run(t.Context(), []string{"coach-smoke"})
			if err == nil || !strings.Contains(err.Error(), "without service configuration") {
				t.Fatalf("started with %s: %v", name, err)
			}
		})
	}
}
