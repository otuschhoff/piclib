package bootstrap

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const Version = "0.0.0-phase09"

type Options struct {
	DriveSecretDirectory  string       `json:"-"`
	DriveOAuthRedirectURI string       `json:"-"`
	DriveOAuthConfig      string       `json:"-"`
	AccessList            bool         `json:"-"`
	AccessTokenIssue      string       `json:"-"`
	AccessTokenRotate     string       `json:"-"`
	AccessTokenRevoke     string       `json:"-"`
	AccessDeviceRevoke    string       `json:"-"`
	AccessRole            string       `json:"-"`
	AccessScope           string       `json:"-"`
	AccessLabel           string       `json:"-"`
	AccessLifetime        string       `json:"-"`
	AccessRevision        string       `json:"-"`
	RemoteSessionMaxAge   string       `json:"-"`
	UsersList             bool         `json:"-"`
	UserName              string       `json:"-"`
	UserRole              string       `json:"-"`
	UserStatus            string       `json:"-"`
	UserRevision          string       `json:"-"`
	UserPasswordStdin     bool         `json:"-"`
	RestoreBackup         string       `json:"-"`
	RestorePortable       string       `json:"-"`
	RestoreOriginals      string       `json:"-"`
	RestoreWatermark      string       `json:"-"`
	RevokeRoots           []string     `json:"-"`
	AuthorizeRoots        []string     `json:"-"`
	Server                ServerConfig `json:"server"`
	InspectApple          string       `json:"-"`
	AppleClosedCopy       bool         `json:"-"`
	Prototype             string       `json:"-"`
	PrototypeCount        int          `json:"-"`
	GridSmoke             bool         `json:"-"`
	Version               bool         `json:"-"`
	SmokeTest             bool         `json:"-"`
	BrowseSmoke           bool         `json:"-"`
	Mode                  string       `json:"mode"`
	Serve                 bool         `json:"serve"`
	Listen                string       `json:"listen"`
	Library               string       `json:"library"`
	Config                string       `json:"-"`
	Inspect               string       `json:"-"`
	Preview               string       `json:"-"`
	RawDecode             bool         `json:"-"`
}

func Parse(args []string, output io.Writer) (Options, error) {
	options := Options{Mode: "auto", Listen: "127.0.0.1:8080"}
	var cli Options
	var server bool
	flags := flag.NewFlagSet("piclib", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.StringVar(&cli.DriveOAuthConfig, "drive-oauth-config", "", "trusted local Google OAuth client JSON path; never browser supplied or saved in catalog backups")
	flags.StringVar(&cli.DriveOAuthRedirectURI, "drive-oauth-redirect-uri", "", "registered OAuth callback URI selected by the trusted startup operator")
	flags.StringVar(&cli.DriveSecretDirectory, "drive-secrets-dir", "", "private credential directory outside the library and backups; defaults to a protected library sibling")
	flags.BoolVar(&cli.AccessList, "access-list", false, "offline owner administration: list tokens, devices and remote policy without secrets")
	flags.StringVar(&cli.AccessTokenIssue, "access-token-issue", "", "issue a token for this username; secret is shown once on stdout")
	flags.StringVar(&cli.AccessTokenRotate, "access-token-rotate", "", "rotate this token ID; requires --access-revision; new secret shown once")
	flags.StringVar(&cli.AccessTokenRevoke, "access-token-revoke", "", "revoke this token ID and its devices")
	flags.StringVar(&cli.AccessDeviceRevoke, "access-device-revoke", "", "revoke this browser device ID")
	flags.StringVar(&cli.AccessRole, "access-role", "", "token role ceiling: viewer, editor or owner, never above the named user's role")
	flags.StringVar(&cli.AccessScope, "access-scope", "", "token scope: enroll or api")
	flags.StringVar(&cli.AccessLabel, "access-label", "", "descriptive token device label")
	flags.StringVar(&cli.AccessLifetime, "access-lifetime", "", "token lifetime from 1h to 2160h (90 days); defaults to 24h")
	flags.StringVar(&cli.AccessRevision, "access-revision", "", "current token or policy revision for rotation or policy changes")
	flags.StringVar(&cli.RemoteSessionMaxAge, "remote-session-max-age", "", "absolute browser session maximum from 1h to 2160h; defaults to 720h")
	flags.BoolVar(&cli.UsersList, "users-list", false, "offline owner administration: list named users without credentials")
	flags.StringVar(&cli.UserName, "user-name", "", "offline owner administration: create or update this named user")
	flags.StringVar(&cli.UserRole, "user-role", "", "editor or viewer (owner is fixed)")
	flags.StringVar(&cli.UserStatus, "user-status", "", "enabled or disabled")
	flags.StringVar(&cli.UserRevision, "user-revision", "", "required current principal revision when updating a user")
	flags.BoolVar(&cli.UserPasswordStdin, "user-password-stdin", false, "read the new password from stdin, never an argument or configuration")
	flags.BoolVar(&cli.Version, "version", false, "print the version")
	flags.BoolVar(&cli.SmokeTest, "smoke-test", false, "exercise the native runtime with a disposable --library (test harness only)")
	flags.BoolVar(&cli.BrowseSmoke, "library-smoke-test", false, "exercise production browsing in an explicitly seeded disposable --library (test harness only)")
	flags.StringVar(&cli.Mode, "mode", "auto", "auto, desktop, or server")
	flags.BoolVar(&server, "server", false, "alias for --mode=server")
	flags.BoolVar(&cli.Serve, "serve", false, "start browser access alongside desktop")
	flags.StringVar(&cli.Listen, "listen", options.Listen, "loopback IP:port for browser access; port 0 explicitly requests an available port")
	flags.StringVar(&cli.Server.PublicURL, "public-url", "", "canonical HTTPS origin for direct TLS or a strictly loopback reverse proxy")
	flags.StringVar(&cli.Server.TLSCert, "tls-cert", "", "PEM certificate chain for direct browser HTTPS")
	flags.StringVar(&cli.Server.TLSKey, "tls-key", "", "PEM private key for direct browser HTTPS (never exposed in API)")
	flags.BoolVar(&cli.Server.AllowRemote, "allow-remote", false, "explicitly confirm a configured non-loopback HTTPS listener for this startup")
	flags.StringVar(&cli.Library, "library", "", "library state directory (not a photo source)")
	flags.StringVar(&cli.RestoreBackup, "restore-backup", "", "offline restore of a native private backup into a new --library directory")
	flags.StringVar(&cli.RestorePortable, "restore-portable", "", "offline import of a portable archive into a new --library directory")
	flags.StringVar(&cli.RestoreOriginals, "restore-originals", "", "new external originals directory for --restore-portable")
	flags.StringVar(&cli.RestoreWatermark, "restore-watermark", "", "newer retained manifest JSON whose counters must be reconciled before restore")
	flags.StringVar(&cli.Config, "config", "", "read saved settings from a JSON file")
	flags.StringVar(&cli.Inspect, "inspect", "", "read-only imaging/metadata inspection of one explicit local file")
	flags.StringVar(&cli.Preview, "preview-out", "", "write a new JPEG derivative for --inspect (never overwrites)")
	flags.BoolVar(&cli.RawDecode, "raw-decode", false, "force supported libraw-go ORF sensor rendering rather than embedded preview for --inspect")
	flags.StringVar(&cli.Prototype, "prototype-fixtures", "", "enable memory-only photo-grid prototype using the licensed fixture directory")
	flags.IntVar(&cli.PrototypeCount, "prototype-count", 20000, "prototype dataset: 20000 or 100000 synthetic records with real thumbnails")
	flags.BoolVar(&cli.GridSmoke, "grid-smoke-test", false, "measure the rendered native photo grid (requires prototype and disposable library)")
	flags.StringVar(&cli.InspectApple, "inspect-apple", "", "read-only structural inspection of one explicitly selected Apple library package copy")
	flags.BoolVar(&cli.AppleClosedCopy, "apple-closed-copy", false, "confirm --inspect-apple is an explicitly selected closed copy, not a live Photos/Aperture library")
	flags.Func("authorize-root", "explicitly authorize one read-only local source directory (repeatable; never scans it)", func(value string) error { cli.AuthorizeRoots = append(cli.AuthorizeRoots, value); return nil })
	flags.Func("revoke-root", "revoke one source root ID before resuming work (repeatable)", func(value string) error { cli.RevokeRoots = append(cli.RevokeRoots, value); return nil })
	if err := flags.Parse(args); err != nil {
		return Options{}, err
	}
	if flags.NArg() != 0 {
		return Options{}, fmt.Errorf("unexpected positional arguments: %v", flags.Args())
	}
	access := cli.AccessList || cli.AccessTokenIssue != "" || cli.AccessTokenRotate != "" || cli.AccessTokenRevoke != "" || cli.AccessDeviceRevoke != "" || cli.RemoteSessionMaxAge != "" || cli.AccessRole != "" || cli.AccessScope != "" || cli.AccessLabel != "" || cli.AccessLifetime != "" || cli.AccessRevision != ""
	if access {
		invalid, actions := false, 0
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "access-list", "access-token-issue", "access-token-rotate", "access-token-revoke", "access-device-revoke", "remote-session-max-age":
				actions++
			case "library", "access-role", "access-scope", "access-label", "access-lifetime", "access-revision":
			default:
				invalid = true
			}
		})
		if invalid || actions != 1 || cli.Library == "" {
			return Options{}, fmt.Errorf("offline access administration is standalone and requires explicit --library and exactly one access action")
		}
		issue := cli.AccessTokenIssue != ""
		revision := cli.AccessTokenRotate != "" || cli.RemoteSessionMaxAge != ""
		if !issue && (cli.AccessRole != "" || cli.AccessScope != "" || cli.AccessLabel != "" || cli.AccessLifetime != "") || !revision && cli.AccessRevision != "" || revision && cli.AccessRevision == "" {
			return Options{}, fmt.Errorf("token issue options require --access-token-issue; rotation and policy changes require only their current --access-revision")
		}
		if issue && ((cli.AccessRole != "viewer" && cli.AccessRole != "editor" && cli.AccessRole != "owner") || (cli.AccessScope != "enroll" && cli.AccessScope != "api") || cli.AccessLabel == "") {
			return Options{}, fmt.Errorf("token issuance requires --access-role, --access-scope enroll|api and --access-label")
		}
		for _, value := range []string{cli.AccessLifetime, cli.RemoteSessionMaxAge} {
			if value != "" {
				d, err := time.ParseDuration(value)
				if err != nil || d < time.Hour || d > 90*24*time.Hour || d%time.Second != 0 {
					return Options{}, fmt.Errorf("access lifetime must be a whole number of seconds between 1h and 2160h")
				}
			}
		}
		var err error
		cli.Library, err = filepath.Abs(cli.Library)
		return cli, err
	}
	if cli.UsersList || cli.UserName != "" || cli.UserRole != "" || cli.UserStatus != "" || cli.UserRevision != "" || cli.UserPasswordStdin {
		invalid := false
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "library", "users-list", "user-name", "user-role", "user-status", "user-revision", "user-password-stdin":
			default:
				invalid = true
			}
		})
		if invalid || cli.Library == "" || cli.UsersList && (cli.UserName != "" || cli.UserRole != "" || cli.UserStatus != "" || cli.UserRevision != "" || cli.UserPasswordStdin) || !cli.UsersList && cli.UserName == "" {
			return Options{}, fmt.Errorf("offline user administration is standalone and requires explicit --library and either --users-list or --user-name")
		}
		if cli.UserRole != "" && cli.UserRole != "editor" && cli.UserRole != "viewer" || cli.UserStatus != "" && cli.UserStatus != "enabled" && cli.UserStatus != "disabled" {
			return Options{}, fmt.Errorf("user role must be editor/viewer and status enabled/disabled")
		}
		var err error
		cli.Library, err = filepath.Abs(cli.Library)
		return cli, err
	}
	if cli.RestoreBackup != "" || cli.RestorePortable != "" {
		invalid := false
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "library", "restore-backup", "restore-portable", "restore-originals", "restore-watermark":
			default:
				invalid = true
			}
		})
		if invalid || cli.Library == "" || (cli.RestoreBackup != "" && cli.RestorePortable != "") || (cli.RestorePortable != "" && cli.RestoreOriginals == "") || (cli.RestoreBackup != "" && cli.RestoreOriginals != "") {
			return Options{}, fmt.Errorf("offline restore is standalone, requires a new --library and exactly one archive; portable import also requires --restore-originals")
		}
		var err error
		cli.Library, err = filepath.Abs(cli.Library)
		if err != nil {
			return Options{}, err
		}
		return cli, nil
	}
	if cli.RestoreOriginals != "" || cli.RestoreWatermark != "" {
		return Options{}, fmt.Errorf("restore companions require an offline restore archive")
	}
	if cli.Version && cli.SmokeTest {
		return Options{}, fmt.Errorf("--version and --smoke-test cannot be combined")
	}
	if cli.Config != "" {
		file, err := os.Open(cli.Config)
		if err != nil {
			return Options{}, fmt.Errorf("open config: %w", err)
		}
		defer file.Close()
		if info, err := file.Stat(); err != nil {
			return Options{}, fmt.Errorf("stat config: %w", err)
		} else if info.Size() > 1<<20 {
			return Options{}, fmt.Errorf("config exceeds 1 MiB")
		}
		decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
		decoder.DisallowUnknownFields()
		saved := &options
		if err := decoder.Decode(&saved); err != nil {
			return Options{}, fmt.Errorf("decode config: %w", err)
		}
		if saved == nil {
			return Options{}, fmt.Errorf("config must be a JSON object, not null")
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return Options{}, fmt.Errorf("config must contain exactly one JSON object")
		}
	}
	explicitMode := false
	explicitCount := false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "mode":
			options.Mode, explicitMode = cli.Mode, true
		case "serve":
			options.Serve = cli.Serve
		case "listen":
			options.Listen = cli.Listen
		case "library":
			options.Library = cli.Library
		case "public-url":
			options.Server.PublicURL = cli.Server.PublicURL
		case "tls-cert":
			options.Server.TLSCert = cli.Server.TLSCert
		case "tls-key":
			options.Server.TLSKey = cli.Server.TLSKey
		case "prototype-count":
			explicitCount = true
		}
	})
	options.Config, options.Version, options.SmokeTest = cli.Config, cli.Version, cli.SmokeTest
	options.DriveOAuthConfig = cli.DriveOAuthConfig
	options.DriveOAuthRedirectURI = cli.DriveOAuthRedirectURI
	options.DriveSecretDirectory = cli.DriveSecretDirectory
	if options.DriveOAuthRedirectURI != "" && options.DriveOAuthConfig == "" {
		return Options{}, fmt.Errorf("--drive-oauth-redirect-uri requires --drive-oauth-config")
	}
	if options.DriveSecretDirectory != "" && options.DriveOAuthConfig == "" {
		return Options{}, fmt.Errorf("--drive-secrets-dir requires --drive-oauth-config")
	}
	if options.DriveSecretDirectory != "" {
		var err error
		options.DriveSecretDirectory, err = filepath.Abs(options.DriveSecretDirectory)
		if err != nil {
			return Options{}, err
		}
	}
	if options.DriveOAuthConfig != "" {
		if cli.Version || cli.Inspect != "" || cli.InspectApple != "" || cli.Prototype != "" || cli.SmokeTest || cli.BrowseSmoke || cli.GridSmoke {
			return Options{}, fmt.Errorf("--drive-oauth-config requires ordinary desktop/server runtime")
		}
		var err error
		options.DriveOAuthConfig, err = filepath.Abs(options.DriveOAuthConfig)
		if err != nil {
			return Options{}, err
		}
	}
	options.BrowseSmoke = cli.BrowseSmoke
	options.Server.AllowRemote = cli.Server.AllowRemote
	options.AuthorizeRoots = cli.AuthorizeRoots
	options.RevokeRoots = cli.RevokeRoots
	if (len(options.AuthorizeRoots) > 0 || len(options.RevokeRoots) > 0) && (cli.Version || cli.Inspect != "" || cli.InspectApple != "" || cli.Prototype != "" || cli.SmokeTest || cli.GridSmoke) {
		return Options{}, fmt.Errorf("source authorization flags cannot be combined with inspection, prototype, version or smoke modes")
	}
	options.Inspect, options.Preview, options.RawDecode = cli.Inspect, cli.Preview, cli.RawDecode
	options.Prototype, options.PrototypeCount, options.GridSmoke = cli.Prototype, cli.PrototypeCount, cli.GridSmoke
	options.InspectApple, options.AppleClosedCopy = cli.InspectApple, cli.AppleClosedCopy
	if options.InspectApple != "" {
		if !options.AppleClosedCopy || options.Inspect != "" || options.Prototype != "" || explicitCount || options.Version || options.SmokeTest || options.GridSmoke || options.Serve || options.Mode != "auto" || server || options.Library != "" || options.Preview != "" || options.RawDecode {
			return Options{}, fmt.Errorf("--inspect-apple is standalone and requires --apple-closed-copy; do not combine it with runtime, imaging, or prototype options")
		}
		var err error
		options.InspectApple, err = filepath.Abs(options.InspectApple)
		if err != nil {
			return Options{}, err
		}
	} else if options.AppleClosedCopy {
		return Options{}, fmt.Errorf("--apple-closed-copy requires --inspect-apple")
	}
	if options.Prototype != "" {
		var err error
		options.Prototype, err = filepath.Abs(options.Prototype)
		if err != nil {
			return Options{}, err
		}
		if options.Inspect != "" || options.Version || options.SmokeTest || (options.PrototypeCount != 20000 && options.PrototypeCount != 100000) {
			return Options{}, fmt.Errorf("prototype requires 20000/100000 records and cannot be combined with inspect/version/runtime smoke")
		}
	} else if options.GridSmoke || explicitCount {
		return Options{}, fmt.Errorf("prototype options require --prototype-fixtures")
	}
	if options.GridSmoke && (options.Library == "" || options.Mode == "server" || server) {
		return Options{}, fmt.Errorf("grid smoke requires desktop and an explicit disposable --library")
	}
	if server {
		if explicitMode && options.Mode != "server" {
			return Options{}, fmt.Errorf("--server conflicts with --mode=%s", options.Mode)
		}
		options.Mode = "server"
	}
	if options.Mode != "auto" && options.Mode != "desktop" && options.Mode != "server" {
		return Options{}, fmt.Errorf("invalid mode %q: use auto, desktop, or server", options.Mode)
	}
	if options.Inspect != "" && (options.Version || options.SmokeTest || options.Serve || options.Mode != "auto") {
		return Options{}, fmt.Errorf("--inspect is a standalone read-only command, not a desktop/server startup mode")
	}
	if options.Inspect == "" && (options.Preview != "" || options.RawDecode) {
		return Options{}, fmt.Errorf("--preview-out and --raw-decode require --inspect")
	}
	if (options.Inspect != "" || options.InspectApple != "" || options.Version) && (options.Server.PublicURL != "" || options.Server.TLSCert != "" || options.Server.TLSKey != "" || options.Server.AllowRemote) {
		return Options{}, fmt.Errorf("server exposure settings cannot be combined with standalone informational/inspection modes")
	}
	if err := options.Server.Validate(options.Listen, options.Server.AllowRemote); err != nil {
		return Options{}, err
	}
	if options.SmokeTest && (options.Library == "" || options.Mode == "server") {
		return Options{}, fmt.Errorf("--smoke-test requires an explicit disposable --library and desktop mode")
	}
	if options.BrowseSmoke && (options.Library == "" || options.Mode == "server" || options.SmokeTest || options.Version || options.Prototype != "" || options.Inspect != "" || options.InspectApple != "" || len(options.AuthorizeRoots) > 0 || len(options.RevokeRoots) > 0) {
		return Options{}, fmt.Errorf("--library-smoke-test requires desktop and an explicitly seeded disposable --library, without other test/inspection/authorization modes")
	}
	if options.BrowseSmoke && options.Serve {
		remote, err := ListenRemote(options.Listen)
		if err != nil || remote || options.Server.PublicURL != "" || options.Server.TLSCert != "" || options.Server.TLSKey != "" || options.Server.AllowRemote {
			return Options{}, fmt.Errorf("combined native acceptance requires private loopback browser access without remote/TLS configuration")
		}
	}
	if options.Library != "" {
		var err error
		options.Library, err = filepath.Abs(options.Library)
		if err != nil {
			return Options{}, fmt.Errorf("resolve library: %w", err)
		}
	}
	return options, nil
}

// Resolve is pure: native initialization must happen only after this decision.
func Resolve(requested, goos, display, wayland string) string {
	if requested != "auto" {
		return requested
	}
	if goos == "linux" && display == "" && wayland == "" {
		return "server"
	}
	return "desktop"
}

func ValidateListen(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: expected loopback IP:port", address)
	}
	ip := net.ParseIP(host)
	n, err := strconv.Atoi(port)
	if ip == nil || !ip.IsLoopback() || err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("invalid listen address %q: private listeners require literal loopback IPs and ports 0-65535", address)
	}
	return nil
}
