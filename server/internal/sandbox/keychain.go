package sandbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const KeychainEnv = "ACORN_KEYCHAIN"

func KeychainSocket(dataDir string) string { return filepath.Join(dataDir, "keychain.sock") }

const (
	claudeItem    = "Claude Code-credentials"
	claudeKeyItem = "Claude Code"
	maxKeychain   = 1 << 20
)

type keychainRequest struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin,omitempty"`
}

type keychainAnswer struct {
	Code   int    `json:"code"`
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
}

type Keychain struct {
	AgentHome string
	Security  string

	mu sync.Mutex
}

func (k *Keychain) Serve(ctx context.Context, dataDir, acornBin string) error {
	if err := writeHelpers(dataDir, acornBin); err != nil {
		return err
	}
	sock := KeychainSocket(dataDir)
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return err
	}
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	go func() {
		defer stop()
		for {
			c, err := ln.Accept()
			if err != nil {
				if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(30 * time.Second))
				var req keychainRequest
				if json.NewDecoder(io.LimitReader(c, maxKeychain)).Decode(&req) != nil {
					return
				}
				_ = json.NewEncoder(c).Encode(k.answer(ctx, req))
			}()
		}
	}()
	return nil
}

func refused(msg string) keychainAnswer {
	return keychainAnswer{Code: 1, Stderr: "security: " + msg + "\n"}
}

var notFound = keychainAnswer{Code: 44, Stderr: "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"}

var account = regexp.MustCompile(`^[A-Za-z0-9_.@][A-Za-z0-9_.@ -]{0,63}$`)

func (k *Keychain) answer(ctx context.Context, req keychainRequest) keychainAnswer {
	k.mu.Lock()
	defer k.mu.Unlock()
	args := req.Args
	if len(args) == 1 && args[0] == "-i" {
		var err error
		if args, err = splitSecurity(strings.TrimSpace(req.Stdin)); err != nil {
			return refused(err.Error())
		}
	}
	if len(args) == 0 {
		return refused("no command")
	}
	if args[0] == "show-keychain-info" {
		return keychainAnswer{}
	}
	var acct, service, value string
	var haveValue, print bool
	for i := 1; i < len(args); i++ {
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch args[i] {
		case "-a":
			acct = next()
		case "-s":
			service = next()
		case "-U":
		case "-w":
			if args[0] == "find-generic-password" {
				print = true
			} else {
				value, haveValue = next(), true
			}
		case "-X":
			b, err := hex.DecodeString(next())
			if err != nil {
				return refused("the value is not hexadecimal")
			}
			value, haveValue = string(b), true
		default:
			return refused("not available to bots")
		}
	}
	if service != claudeItem && service != claudeKeyItem {
		return refused("the keychain is closed to bots. Use Acorn's secrets: acorn secret list")
	}
	if !account.MatchString(acct) {
		return refused("bad account")
	}
	switch args[0] {
	case "find-generic-password":
		cur, ok := k.read(ctx, acct, service)
		if !ok {
			return notFound
		}
		if !print {
			return keychainAnswer{}
		}
		if service == claudeItem {
			if _, ok := object([]byte(cur)); !ok {
				return notFound
			}
			cur = string(forBots([]byte(cur)))
		}
		return keychainAnswer{Stdout: cur + "\n"}
	case "add-generic-password":
		if service != claudeItem || !haveValue {
			return refused("not available to bots")
		}
		return k.renew(ctx, acct, value)
	}
	return refused("not available to bots")
}

func (k *Keychain) file() string { return filepath.Join(k.AgentHome, ".claude", ".credentials.json") }

func (k *Keychain) run(ctx context.Context, stdin string, args ...string) (string, error) {
	prog := k.Security
	if prog == "" {
		prog = "/usr/bin/security"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func (k *Keychain) read(ctx context.Context, acct, service string) (string, bool) {
	if v, err := k.run(ctx, "", "find-generic-password", "-a", acct, "-w", "-s", service); err == nil && v != "" {
		return v, true
	}
	if service == claudeItem {
		if b, err := os.ReadFile(k.file()); err == nil && len(bytes.TrimSpace(b)) > 0 {
			return string(bytes.TrimSpace(b)), true
		}
	}
	return "", false
}

func (k *Keychain) renew(ctx context.Context, acct, value string) keychainAnswer {
	cur, err := k.run(ctx, "", "find-generic-password", "-a", acct, "-w", "-s", claudeItem)
	inKeychain := err == nil && cur != ""
	if !inKeychain {
		b, err := os.ReadFile(k.file())
		if err != nil {
			return refused("nobody is signed in. Sign in under Settings › Brains in the Acorn app")
		}
		cur = string(b)
	}
	if _, ok := object([]byte(cur)); !ok {
		return refused("the stored sign-in is not readable")
	}
	merged, _ := renewal([]byte(cur), []byte(value))
	if merged == nil {
		return refused("this does not renew the sign-in of Claude Code")
	}
	if !inKeychain {
		if _, err := writeReal(k.file(), merged); err != nil {
			return refused("could not store the sign-in")
		}
		return keychainAnswer{}
	}
	hexed := hex.EncodeToString(merged)
	// Over stdin the value is in no process list. "security -i" cuts lines at
	// 4096 characters, so Claude Code passes a longer one as an argument too.
	line := fmt.Sprintf("add-generic-password -U -a \"%s\" -s \"%s\" -X \"%s\"\n", acct, claudeItem, hexed)
	if len(line) < 4000 {
		_, err = k.run(ctx, line, "-i")
	} else {
		_, err = k.run(ctx, "", "add-generic-password", "-U", "-a", acct, "-s", claudeItem, "-X", hexed)
	}
	if err != nil {
		return refused("could not store the sign-in")
	}
	return keychainAnswer{}
}

func splitSecurity(line string) ([]string, error) {
	if strings.ContainsAny(line, "\r\n") {
		return nil, errors.New("one command at a time")
	}
	var out []string
	var cur strings.Builder
	var quote rune
	word := false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, word = r, true
		case r == ' ' || r == '\t':
			if word {
				out = append(out, cur.String())
				cur.Reset()
				word = false
			}
		default:
			cur.WriteRune(r)
			word = true
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote is not closed")
	}
	if word {
		out = append(out, cur.String())
	}
	return out, nil
}

func Security(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	req := keychainRequest{Args: args}
	if len(args) == 1 && args[0] == "-i" {
		b, _ := io.ReadAll(io.LimitReader(stdin, maxKeychain/2))
		req.Stdin = string(b)
	}
	c, err := net.DialTimeout("unix", os.Getenv(KeychainEnv), 5*time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "security: the keychain is closed to bots")
		return 1
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	var a keychainAnswer
	if json.NewEncoder(c).Encode(req) != nil || json.NewDecoder(c).Decode(&a) != nil {
		fmt.Fprintln(stderr, "security: the Acorn server did not answer")
		return 1
	}
	io.WriteString(stdout, a.Stdout)
	io.WriteString(stderr, a.Stderr)
	return a.Code
}
