package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mdp/qrterminal/v3"
	"golang.org/x/term"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tailscale"
)

func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	var c common
	c.register(fs)
	name := fs.String("name", "", "server name shown in the apps (default: this computer's name)")
	noPair := fs.Bool("no-pair-code", false, "do not print a pairing code (the installer prints one after the service starts)")
	fs.Parse(args)
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	fmt.Print("\n🌰 Welcome to Acorn\n\nAcorn keeps your AI bots running on this computer, day and night.\nYou talk to them from the Acorn app on your Mac or iPhone.\n\n")

	// 1. Data folder.
	created := false
	if _, err := os.Stat(c.data); errors.Is(err, os.ErrNotExist) {
		created = true
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return fmt.Errorf("cannot create the data folder %s: %v", c.data, err)
	}
	status := "already there"
	if created {
		status = "created"
	}
	fmt.Printf("  ✓ Data folder   %s (%s)\n", c.data, status)

	// 2. Master key.
	keyPath := filepath.Join(c.data, app.MasterKeyFile)
	switch err := app.CreateMasterKey(c.data); {
	case err == nil:
		fmt.Printf("  ✓ Master key    %s (created; only you can read it)\n", keyPath)
		fmt.Println("                  Back it up: without it, saved secrets and API keys cannot be read.")
	case errors.Is(err, iofs.ErrExist):
		fmt.Printf("  ✓ Master key    %s (kept the existing key)\n", keyPath)
	default:
		return fmt.Errorf("cannot create the master key: %v", err)
	}

	ctx := context.Background()
	key, err := loadKey(c.data)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, app.DBPath(c.data), key)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := c.savePlace(); err != nil {
		return err
	}

	// 3. Server name.
	current, _ := st.Setting(ctx, api.SettingServerName)
	n := strings.TrimSpace(*name)
	if n == "" && current == "" {
		def := defaultServerName()
		n = ask(fmt.Sprintf("  ? Name for this server [%s]: ", def), def)
	}
	if n != "" {
		if err := st.SetSetting(ctx, api.SettingServerName, n); err != nil {
			return err
		}
		current = n
	}
	fmt.Printf("  ✓ Server name   %s\n", current)
	if err := st.SetSetting(ctx, api.SettingSetupComplete, "1"); err != nil {
		return err
	}

	if *noPair {
		return nil
	}
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Start the server and keep it running:")
	fmt.Printf("       acorn serve --data %s\n", c.data)
	fmt.Println("  2. Open the Acorn app and connect with this code:")
	return printPairing(ctx, st, c, domain.RightsAll)
}

func cmdPair(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	var c common
	c.register(fs)
	codeOnly := fs.Bool("code-only", false, "print only the 6-digit code (for scripts)")
	link := fs.Duration("link", 0, "print only a link that pairs one device and works this long, for example 72h")
	rightsFlag := fs.String("rights", string(domain.RightsAll), "what the device may do: all, approve (chat, and allow or deny requests) or chat")
	fs.Parse(args)
	rights := domain.Rights(*rightsFlag)
	if !rights.Valid() {
		return errors.New("--rights must be all, approve or chat")
	}
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := openStore(ctx, c.data)
	if err != nil {
		return err
	}
	defer st.Close()
	if *link > 0 {
		code, err := api.NewPairingLink(ctx, st, rights, *link)
		if err != nil {
			return err
		}
		fmt.Println(api.ConnectLink(serverURL(c), code))
		return nil
	}
	if *codeOnly {
		code, _, err := api.NewPairingCode(ctx, st, rights)
		if err != nil {
			return err
		}
		fmt.Println(code)
		return nil
	}
	fmt.Println("\nConnect an app to this server:")
	return printPairing(ctx, st, c, rights)
}

// printPairing makes a code and shows it with the address and a QR code.
func printPairing(ctx context.Context, st *store.Store, c common, rights domain.Rights) error {
	code, exp, err := api.NewPairingCode(ctx, st, rights)
	if err != nil {
		return err
	}
	addr := serverURL(c)
	link := "acorn://pair?" + url.Values{"url": {addr}, "code": {code}}.Encode()
	fmt.Printf("\n     Address   %s\n", addr)
	fmt.Printf("     Code      %s %s   (works until %s)\n\n", code[:3], code[3:], exp.Local().Format("15:04"))
	fmt.Println("     Or scan this with your iPhone camera:")
	fmt.Println()
	qrterminal.GenerateWithConfig(link, qrterminal.Config{Level: qrterminal.L, Writer: os.Stdout, HalfBlocks: true,
		BlackChar: qrterminal.BLACK_BLACK, WhiteBlackChar: qrterminal.WHITE_BLACK, WhiteChar: qrterminal.WHITE_WHITE,
		BlackWhiteChar: qrterminal.BLACK_WHITE, QuietZone: 2})
	if others := otherAddresses(c); len(others) > 0 {
		fmt.Println("     If the app cannot reach the address above, try one of these:")
		for _, o := range others {
			fmt.Println("       " + o)
		}
	}
	fmt.Println("\n     Need another code later? Run: acorn pair")
	return nil
}

func port(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil || p == "" {
		return "7777"
	}
	return p
}

func serverURL(c common) string {
	if c.url != "" {
		return strings.TrimRight(c.url, "/")
	}
	// A Tailscale name works from every device on the tailnet; a cloud VM's
	// hostname usually doesn't.
	host := tailscaleDNSName()
	if host == "" {
		// Phones find the ".local" name of a Mac. Nobody finds the bare name
		// of a Linux machine, so that one gives its address.
		host, _ = os.Hostname()
		if ip := outboundIP(); ip != "" && !strings.HasSuffix(host, ".local") {
			host = ip
		}
	}
	if host == "" {
		host = "localhost"
	}
	return "http://" + host + ":" + port(c.addr)
}

// tailscaleDNSName is this machine's MagicDNS name ("box.tailnet.ts.net"),
// or "" while Tailscale does not connect it.
func tailscaleDNSName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	program := tailscale.Program()
	if program == "" {
		return ""
	}
	out, err := exec.CommandContext(ctx, program, "status", "--json").Output()
	if err != nil {
		return ""
	}
	var st struct {
		Self struct {
			DNSName string
			Online  bool
		}
	}
	if json.Unmarshal(out, &st) != nil || !st.Self.Online {
		return ""
	}
	return strings.TrimSuffix(st.Self.DNSName, ".")
}

// outboundIP is the address this machine uses towards the internet, or "".
func outboundIP() string {
	c, err := net.Dial("udp4", "192.0.2.1:9") // no packet is sent
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func otherAddresses(c common) []string {
	if c.url != "" {
		return nil
	}
	shown := serverURL(c)
	var out []string
	ifaces, _ := net.InterfaceAddrs()
	for _, a := range ifaces {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.To4() == nil || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		if u := "http://" + ipn.IP.String() + ":" + port(c.addr); u != shown {
			out = append(out, u)
		}
	}
	return out
}

func defaultServerName() string {
	h := tailscaleDNSName()
	if h == "" {
		h, _ = os.Hostname()
	}
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	if h == "" {
		h = "Acorn"
	}
	return h
}

// ask reads a line when stdin is a terminal, else returns def.
func ask(prompt, def string) string {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return def
	}
	fmt.Print(prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if s := strings.TrimSpace(line); s != "" {
		return s
	}
	return def
}
