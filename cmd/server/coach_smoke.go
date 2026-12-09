package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachexplain"
	"github.com/StephenCotterrell/azulwithfriends/internal/httpapp"
)

func validPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == port
}

func validSmokeOrigin(origin, port string) bool {
	return validPort(port) && (origin == "http://127.0.0.1:"+port || origin == "http://localhost:"+port)
}

// Only explicit numeric loopback or a single absolute Unix socket directory.
// A hostless URL that inherits PGHOST, service files, and secondary/failover
// hosts are unsuitable for a server that writes rooms and runs clock workers.
func localSmokeDatabase(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Opaque != "" ||
		u.Fragment != "" || !strings.HasPrefix(u.Path, "/") || len(u.Path) < 2 || strings.Contains(u.Path[1:], "/") {
		return false
	}
	// pgx reads the first unescaped @ as the userinfo terminator; net/url
	// reads the last. Accept only an unambiguous authority in pgx's URI form.
	rest, ok := strings.CutPrefix(raw, u.Scheme+"://")
	authority, _, _ := strings.Cut(rest, "/")
	if !ok || strings.Count(authority, "@") > 1 {
		return false
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil || strings.Contains(u.Host, ",") {
		return false
	}
	for key, entries := range values {
		if len(entries) != 1 {
			return false
		}
		switch key {
		case "host":
			if u.Host != "" || !filepath.IsAbs(entries[0]) || strings.ContainsAny(entries[0], ",\x00\r\n") {
				return false
			}
		case "port":
			if u.Port() != "" || !validPort(entries[0]) {
				return false
			}
		case "sslmode":
			if entries[0] != "disable" && entries[0] != "require" {
				return false
			}
		default:
			return false
		}
	}
	if values.Has("host") {
		return true
	}
	return net.ParseIP(u.Hostname()).IsLoopback() && (u.Port() == "" || validPort(u.Port()))
}

var errNoSmokeGrant = errors.New("coach-smoke requires fresh confirmation at an interactive terminal")

func confirmSmoke(ctx context.Context, terminal io.ReadWriter, challenge string) error {
	expected := "ARM " + challenge
	if _, err := fmt.Fprintf(terminal, "Arm one OpenAI request for this local disposable game using %s (up to 128 output tokens). The attempt is consumed even on failure.\nTo authorize it, type %s and press Enter: ", coachexplain.Model, expected); err != nil {
		return errNoSmokeGrant
	}
	reply := make(chan bool, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(terminal, int64(len(expected)+2))).ReadString('\n')
		reply <- err == nil && strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") == expected
	}()
	select {
	case ok := <-reply:
		if ok && ctx.Err() == nil {
			return nil
		}
	case <-ctx.Done():
	}
	return errNoSmokeGrant
}

func armCoachSmoke(ctx context.Context, labs *httpapp.Labs) error {
	// The controlling terminal supplies both the prompt and the reply. A
	// redirected stdout (e.g. a secret-manager wrapper) still works; piped
	// input, fixed command arguments and normal daemon restarts cannot arm it.
	input, err := os.Stdin.Stat()
	if err != nil || input.Mode()&os.ModeCharDevice == 0 {
		return errNoSmokeGrant
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errNoSmokeGrant
	}
	defer tty.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := confirmSmoke(ctx, tty, rand.Text()[:12]); err != nil {
		return err
	}
	provider, err := coachexplain.NewOneShot(os.Getenv("OPENAI_API_KEY"))
	if err != nil {
		return errors.New("coach-smoke requires a server-only OPENAI_API_KEY")
	}
	return labs.EnableStagedExplanations(provider)
}
