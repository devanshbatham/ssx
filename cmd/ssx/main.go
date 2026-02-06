package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

type Config struct {
	DefaultUser string  `json:"default_user"`
	Hosts       []Host  `json:"hosts"`
	Options     Options `json:"options"`
}

type Options struct {
	AcceptNewHostKey bool   `json:"accept_new_host_key"`
	StrictHostKey    string `json:"strict_host_key_checking"`
	KnownHostsFile   string `json:"known_hosts_file"`
	DefaultIdentity  string `json:"default_identity_file"`
}

type Host struct {
	Name           string            `json:"name"`
	Address        string            `json:"address"`
	User           string            `json:"user"`
	Port           int               `json:"port"`
	IdentityFile   string            `json:"identity_file"`
	ProxyJump      string            `json:"proxy_jump"`
	Options        map[string]string `json:"options"`
	KnownHostsFile string            `json:"known_hosts_file"`
	LastLogin      string            `json:"last_login"`
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		printUsage()
		return
	}

	allowMissing := cmd == "add"
	cfgPath, cfg, err := loadConfig(allowMissing)
	if err != nil {
		fatal(err.Error())
	}

	switch cmd {
	case "list":
		listHosts(cfg)
	case "add":
		handleAdd(cfgPath, cfg, os.Args[2:])
	case "rm":
		handleRemove(cfgPath, cfg, os.Args[2:])
	case "gen":
		handleGen(os.Args[2:])
	case "transfer":
		handleTransfer(cfgPath, cfg, os.Args[2:])
	case "help":
		printUsage()
	default:
		handleSSH(cfgPath, cfg, os.Args[1:])
	}
}

func handleAdd(cfgPath string, cfg Config, args []string) {
	if len(args) < 2 {
		fatal("usage: ssx add <name> <address> [--user root] [--port 22] [--identity ~/.ssh/id_ed25519] [--proxy-jump bastion]")
	}
	name := args[0]
	address := args[1]
	host, err := parseAddArgs(name, address, args[2:])
	if err != nil {
		fatal(err.Error())
	}
	if err := addHost(cfgPath, cfg, host); err != nil {
		fatal(err.Error())
	}
	fmt.Printf("added %s -> %s\n", host.Name, host.Address)
}

func handleRemove(cfgPath string, cfg Config, args []string) {
	if len(args) < 1 {
		fatal("usage: ssx rm <name>")
	}
	if err := removeHost(cfgPath, cfg, args[0]); err != nil {
		fatal(err.Error())
	}
	fmt.Printf("removed %s\n", args[0])
}

func handleGen(args []string) {
	if err := runCmd("ssh-keygen", args); err != nil {
		fatal(err.Error())
	}
}

func handleSSH(cfgPath string, cfg Config, args []string) {
	if len(args) < 1 {
		fatal("missing host")
	}
	if err := runSSH(cfgPath, cfg, args[0], args[1:]); err != nil {
		fatal(err.Error())
	}
}

func handleTransfer(cfgPath string, cfg Config, args []string) {
	src, dst, recursive, err := parseTransferArgs(args)
	if err != nil {
		fatal(err.Error())
	}
	srcHost, srcPath, srcIsRemote := splitRemotePath(src)
	dstHost, dstPath, dstIsRemote := splitRemotePath(dst)

	if srcIsRemote == dstIsRemote {
		fatal("usage: ssx transfer <src> <dst> [-r|--recursive] (exactly one side must be remote: host:/path)")
	}

	if srcIsRemote {
		if err := runFetch(cfgPath, cfg, srcHost, srcPath, dst, recursive); err != nil {
			fatal(err.Error())
		}
		return
	}

	if err := runTransfer(cfgPath, cfg, src, dstHost, dstPath, recursive); err != nil {
		fatal(err.Error())
	}
}

func printUsage() {
	fmt.Println("ssx usage:")
	fmt.Println("  ssx list")
	fmt.Println("  ssx add <name> <address> [--user root] [--port 22] [--identity ~/.ssh/id_ed25519] [--proxy-jump bastion]")
	fmt.Println("  ssx rm <name>")
	fmt.Println("  ssx gen [ssh-keygen args]")
	fmt.Println("  ssx <host> [--] [command]")
	fmt.Println("  ssx transfer <src> <dst> [-r|--recursive]")
	fmt.Println()
	fmt.Println("Transfer examples:")
	fmt.Println("  ssx transfer ./file.txt web1:/root/file.txt")
	fmt.Println("  ssx transfer ./dir web1:/root/dir -r")
	fmt.Println("  ssx transfer web1:/root/file.txt ./file.txt")
	fmt.Println()
	fmt.Println("Config:")
	fmt.Println("  SSX_CONFIG or ~/.config/ssx/hosts.json or ~/.ssx/hosts.json")
}

func listHosts(cfg Config) {
	isTTY := isTerminal(os.Stdout)
	if isTTY {
		if err := runListTUI(cfg); err == nil {
			return
		}
	}

	fmt.Print(renderHostList(cfg, isTTY))
}

type listModel struct {
	cfg Config
}

func (m listModel) Init() tea.Cmd {
	return tea.Quit
}

func (m listModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return m, nil
}

func (m listModel) View() string {
	return renderHostList(m.cfg, true)
}

func runListTUI(cfg Config) error {
	p := tea.NewProgram(listModel{cfg: cfg})
	_, err := p.Run()
	return err
}

func renderHostList(cfg Config, color bool) string {
	headerStyle := lipgloss.NewStyle().Bold(true)
	bulletStyle := lipgloss.NewStyle()
	nameStyle := lipgloss.NewStyle().Bold(true)
	userStyle := lipgloss.NewStyle()
	addrStyle := lipgloss.NewStyle()
	mutedStyle := lipgloss.NewStyle()

	if color {
		headerStyle = headerStyle.Foreground(lipgloss.Color("213"))
		bulletStyle = bulletStyle.Foreground(lipgloss.Color("226"))
		nameStyle = nameStyle.Foreground(lipgloss.Color("45"))
		userStyle = userStyle.Foreground(lipgloss.Color("42"))
		addrStyle = addrStyle.Foreground(lipgloss.Color("214"))
		mutedStyle = mutedStyle.Foreground(lipgloss.Color("244"))
	}

	lines := []string{
		headerStyle.Render("✨ ssx hosts ⚡"),
		"",
	}

	if len(cfg.Hosts) == 0 {
		lines = append(lines, mutedStyle.Render("No hosts configured."))
		return strings.Join(lines, "\n") + "\n"
	}

	for _, h := range cfg.Hosts {
		addr := h.Address
		if h.Port != 0 {
			addr = fmt.Sprintf("%s:%d", h.Address, h.Port)
		}
		user := resolvedUser(cfg, h)
		hostLabel := userStyle.Render(user) + "@" + addrStyle.Render(addr)
		last := formatLastLogin(h.LastLogin)
		lastLabel := mutedStyle.Render("last: ") + mutedStyle.Render(last)
		line := fmt.Sprintf("%s %s %s",
			bulletStyle.Render("⚡"),
			nameStyle.Render(h.Name),
			hostLabel+" "+lastLabel,
		)
		lines = append(lines, line)
	}

	return strings.Join(lines, "\n") + "\n"
}

func isTerminal(file *os.File) bool {
	return isatty.IsTerminal(file.Fd()) || isatty.IsCygwinTerminal(file.Fd())
}

func parseTransferArgs(args []string) (string, string, bool, error) {
	usage := "usage: ssx transfer <src> <dst> [-r|--recursive]"
	if len(args) < 2 {
		return "", "", false, fmt.Errorf(usage)
	}
	if len(args) > 3 {
		return "", "", false, fmt.Errorf(usage)
	}
	recursive := false
	if len(args) == 3 {
		if args[2] != "--recursive" && args[2] != "-r" {
			return "", "", false, fmt.Errorf(usage)
		}
		recursive = true
	}
	return args[0], args[1], recursive, nil
}

func formatLastLogin(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "never"
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.Local().Format("Jan 2, 2006 15:04")
	}
	return value
}

func updateLastLogin(cfgPath string, cfg Config, hostName string) error {
	if hostName == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	updated := false
	for i := range cfg.Hosts {
		if cfg.Hosts[i].Name == hostName {
			cfg.Hosts[i].LastLogin = now
			updated = true
			break
		}
	}
	if !updated {
		return nil
	}
	return writeConfig(cfgPath, cfg)
}

func runSSH(cfgPath string, cfg Config, host string, extra []string) error {
	h, ok := findHost(cfg, host)
	if !ok {
		return fmt.Errorf("unknown host %q (config: %s)", host, cfgPath)
	}

	args := buildSSHArgs(cfg, h)
	args = append(args, targetUserHost(cfg, h))
	if len(extra) > 0 {
		args = append(args, extra...)
	}

	if err := runCmd("ssh", args); err != nil {
		return err
	}
	return updateLastLogin(cfgPath, cfg, h.Name)
}

func runTransfer(cfgPath string, cfg Config, localPath, host, remotePath string, recursive bool) error {
	h, ok := findHost(cfg, host)
	if !ok {
		return fmt.Errorf("unknown host %q (config: %s)", host, cfgPath)
	}

	args := buildSCPArgs(cfg, h)
	if recursive || isDir(localPath) {
		args = append(args, "-r")
	}

	target := fmt.Sprintf("%s:%s", targetUserHost(cfg, h), remotePath)
	args = append(args, localPath, target)

	return runCmd("scp", args)
}

func runFetch(cfgPath string, cfg Config, host, remotePath, localPath string, recursive bool) error {
	h, ok := findHost(cfg, host)
	if !ok {
		return fmt.Errorf("unknown host %q (config: %s)", host, cfgPath)
	}

	args := buildSCPArgs(cfg, h)
	if recursive {
		args = append(args, "-r")
	}
	target := fmt.Sprintf("%s:%s", targetUserHost(cfg, h), remotePath)
	args = append(args, target, localPath)

	return runCmd("scp", args)
}

func buildSSHArgs(cfg Config, h Host) []string {
	args := []string{}
	if h.Port != 0 {
		args = append(args, "-p", fmt.Sprintf("%d", h.Port))
	}
	if identity := resolvedIdentity(cfg, h); identity != "" {
		args = append(args, "-i", expandPath(identity))
	}
	if h.ProxyJump != "" {
		args = append(args, "-J", h.ProxyJump)
	}
	args = append(args, buildCommonOptions(cfg, h)...)
	return args
}

func buildSCPArgs(cfg Config, h Host) []string {
	args := []string{}
	if h.Port != 0 {
		args = append(args, "-P", fmt.Sprintf("%d", h.Port))
	}
	if identity := resolvedIdentity(cfg, h); identity != "" {
		args = append(args, "-i", expandPath(identity))
	}
	if h.ProxyJump != "" {
		// scp accepts ProxyJump via -o for broader compatibility
		args = append(args, "-o", "ProxyJump="+h.ProxyJump)
	}
	args = append(args, buildCommonOptions(cfg, h)...)
	return args
}

func buildCommonOptions(cfg Config, h Host) []string {
	args := []string{}

	strict := cfg.Options.StrictHostKey
	if strict == "" {
		strict = "ask"
	}
	if cfg.Options.AcceptNewHostKey {
		args = append(args, "-o", "StrictHostKeyChecking=accept-new")
	} else if strict != "" {
		args = append(args, "-o", "StrictHostKeyChecking="+strict)
	}

	knownHosts := firstNonEmpty(h.KnownHostsFile, cfg.Options.KnownHostsFile)
	if knownHosts != "" {
		args = append(args, "-o", "UserKnownHostsFile="+expandPath(knownHosts))
	}

	for k, v := range h.Options {
		if k == "" {
			continue
		}
		args = append(args, "-o", fmt.Sprintf("%s=%s", k, v))
	}

	return args
}

func targetUserHost(cfg Config, h Host) string {
	return fmt.Sprintf("%s@%s", resolvedUser(cfg, h), h.Address)
}

func resolvedUser(cfg Config, h Host) string {
	if h.User != "" {
		return h.User
	}
	if cfg.DefaultUser != "" {
		return cfg.DefaultUser
	}
	return "root"
}

func resolvedIdentity(cfg Config, h Host) string {
	if h.IdentityFile != "" {
		return h.IdentityFile
	}
	if cfg.Options.DefaultIdentity != "" {
		return cfg.Options.DefaultIdentity
	}
	return ""
}

func findHost(cfg Config, name string) (Host, bool) {
	for _, h := range cfg.Hosts {
		if h.Name == name {
			return h, true
		}
	}
	return Host{}, false
}

func runCmd(name string, args []string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func loadConfig(allowMissing bool) (string, Config, error) {
	cfgPath := os.Getenv("SSX_CONFIG")
	if cfgPath != "" {
		cfgPath = expandPath(cfgPath)
		cfg, err := readConfig(cfgPath)
		if err == nil {
			return cfgPath, cfg, nil
		}
		if allowMissing && errors.Is(err, fs.ErrNotExist) {
			return cfgPath, Config{}, nil
		}
		return cfgPath, Config{}, err
	}

	paths := []string{
		filepath.Join(userHome(), ".config", "ssx", "hosts.json"),
		filepath.Join(userHome(), ".ssx", "hosts.json"),
	}
	for _, p := range paths {
		cfg, err := readConfig(p)
		if err == nil {
			return p, cfg, nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return p, Config{}, err
	}

	if allowMissing {
		return defaultConfigPath(), Config{}, nil
	}

	return "", Config{}, fmt.Errorf("config not found; set SSX_CONFIG or create ~/.config/ssx/hosts.json")
}

func readConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

func addHost(cfgPath string, cfg Config, host Host) error {
	host.Name = strings.TrimSpace(host.Name)
	host.Address = strings.TrimSpace(host.Address)
	if host.Name == "" || host.Address == "" {
		return fmt.Errorf("name and address are required")
	}
	if _, ok := findHost(cfg, host.Name); ok {
		return fmt.Errorf("host %q already exists", host.Name)
	}

	cfg.Hosts = append(cfg.Hosts, host)
	return writeConfig(cfgPath, cfg)
}

func removeHost(cfgPath string, cfg Config, name string) error {
	if name == "" {
		return fmt.Errorf("name is required")
	}
	updated := []Host{}
	found := false
	for _, h := range cfg.Hosts {
		if h.Name == name {
			found = true
			continue
		}
		updated = append(updated, h)
	}
	if !found {
		return fmt.Errorf("host %q not found", name)
	}
	cfg.Hosts = updated
	return writeConfig(cfgPath, cfg)
}

func writeConfig(path string, cfg Config) error {
	if path == "" {
		path = defaultConfigPath()
	}
	path = expandPath(path)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func userHome() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return "."
}

func expandPath(p string) string {
	if strings.HasPrefix(p, "~") {
		return filepath.Join(userHome(), strings.TrimPrefix(p, "~"))
	}
	return p
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func splitRemotePath(value string) (string, string, bool) {
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func parseAddArgs(name, address string, args []string) (Host, error) {
	host := Host{
		Name:    name,
		Address: address,
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--user":
			i++
			if i >= len(args) {
				return Host{}, fmt.Errorf("missing value for --user")
			}
			host.User = args[i]
		case "--port":
			i++
			if i >= len(args) {
				return Host{}, fmt.Errorf("missing value for --port")
			}
			p, err := parsePort(args[i])
			if err != nil {
				return Host{}, err
			}
			host.Port = p
		case "--identity":
			i++
			if i >= len(args) {
				return Host{}, fmt.Errorf("missing value for --identity")
			}
			host.IdentityFile = args[i]
		case "--proxy-jump":
			i++
			if i >= len(args) {
				return Host{}, fmt.Errorf("missing value for --proxy-jump")
			}
			host.ProxyJump = args[i]
		default:
			return Host{}, fmt.Errorf("unknown flag %q", args[i])
		}
	}
	return host, nil
}

func parsePort(value string) (int, error) {
	p := 0
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid port %q", value)
		}
		p = p*10 + int(r-'0')
	}
	if p <= 0 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q", value)
	}
	return p, nil
}

func defaultConfigPath() string {
	return filepath.Join(userHome(), ".config", "ssx", "hosts.json")
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "ssx:", msg)
	os.Exit(1)
}
