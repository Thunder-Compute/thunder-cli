package utils

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	"github.com/Thunder-Compute/thunder-cli/api"
)

// Sandbox SSH credentials are one Ed25519 key generated on this machine and,
// per workspace, a short-lived certificate over it that every sandbox in that
// workspace accepts. They are cached in the same files the thunder-sandbox
// Python SDK uses, so the SDK and the CLI share one key and its certificates:
//
//	sandbox_keys/id_ed25519                  OpenSSH private key (0600)
//	sandbox_keys/id_ed25519-cert.pub         main workspace certificate line
//	sandbox_keys/id_ed25519-cert.json        {"expires_at": <Unix seconds>}
//	sandbox_keys/id_ed25519-<hash>-cert.pub  another workspace's certificate
//	sandbox_keys/id_ed25519-<hash>-cert.json its expiry
//
// where <hash> is the first 16 hex digits of the SHA-256 of the workspace ID.
// The cache is only an optimisation: when it cannot be written the credential
// is still used from memory.
const (
	sandboxKeysDir          = "sandbox_keys"
	sandboxKeyFile          = "id_ed25519"
	sandboxKeyComment       = "thunder-sandbox"
	sandboxRenewalMargin    = 15 * time.Minute
	sandboxCommandDialLimit = 10 * time.Second
)

// ErrSandboxCommandInterrupted marks a command cancelled after it was sent, so
// it may still be running in the sandbox.
var ErrSandboxCommandInterrupted = errors.New("sandbox command interrupted")

// SandboxCertificateIssuer signs an authorized_keys formatted public key and
// returns the certificate line and when it expires.
type SandboxCertificateIssuer func(ctx context.Context, publicKey string) (certificate string, expiresAt time.Time, err error)

type sandboxCertificateMetadata struct {
	ExpiresAt float64 `json:"expires_at"`
}

// SandboxSigner returns a certificate signer for the sandboxes in workspaceID
// (the main workspace when empty). It reuses the cached key and that
// workspace's certificate unless renew is set or the certificate is missing,
// unreadable, issued for another key or within 15 minutes of expiry; then it
// asks issue for a new certificate for the workspace and caches it.
func SandboxSigner(ctx context.Context, workspaceID string, issue SandboxCertificateIssuer, renew bool) (ssh.Signer, error) {
	certificateFile, metaFile := sandboxCertificateFiles(workspaceID)
	dir, dirErr := ThunderSubdir(sandboxKeysDir)

	key, keyIsNew := loadSandboxKey(dir, dirErr)
	if key == nil {
		_, generated, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("failed to generate sandbox SSH key: %w", err)
		}
		key, keyIsNew = generated, true
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, fmt.Errorf("failed to load sandbox SSH key: %w", err)
	}

	if !renew && !keyIsNew && dirErr == nil {
		if cert := loadSandboxCertificate(dir, certificateFile, metaFile, signer.PublicKey()); cert != nil {
			return ssh.NewCertSigner(cert, signer)
		}
	}

	line, expiresAt, err := issue(ctx, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)
	cert, err := parseSandboxCertificate([]byte(line), signer.PublicKey())
	if err != nil {
		return nil, fmt.Errorf("thunder returned an unusable SSH certificate: %w", err)
	}
	if dirErr == nil {
		saveSandboxCredential(dir, certificateFile, metaFile, key, keyIsNew, line, expiresAt)
	}
	return ssh.NewCertSigner(cert, signer)
}

// sandboxCertificateFiles names the cached certificate and expiry files for
// workspaceID, as the Python SDK names them.
func sandboxCertificateFiles(workspaceID string) (certificateFile, metaFile string) {
	stem := sandboxKeyFile
	if !api.IsMainWorkspace(workspaceID) {
		sum := sha256.Sum256([]byte(workspaceID))
		stem += "-" + hex.EncodeToString(sum[:])[:16]
	}
	return stem + "-cert.pub", stem + "-cert.json"
}

// loadSandboxKey returns the cached key, or nil when there is none or it
// cannot be used, in which case a new key replaces it.
func loadSandboxKey(dir string, dirErr error) (ed25519.PrivateKey, bool) {
	if dirErr != nil {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(dir, sandboxKeyFile))
	if err != nil {
		return nil, false
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	if err != nil {
		return nil, false
	}
	switch key := raw.(type) {
	case ed25519.PrivateKey:
		return key, false
	case *ed25519.PrivateKey:
		return *key, false
	default:
		return nil, false
	}
}

// loadSandboxCertificate returns the cached certificate when it belongs to
// public and stays valid beyond the renewal margin.
func loadSandboxCertificate(dir, certificateFile, metaFile string, public ssh.PublicKey) *ssh.Certificate {
	data, err := os.ReadFile(filepath.Join(dir, certificateFile))
	if err != nil {
		return nil
	}
	cert, err := parseSandboxCertificate(data, public)
	if err != nil {
		return nil
	}
	metaData, err := os.ReadFile(filepath.Join(dir, metaFile))
	if err != nil {
		return nil
	}
	var meta sandboxCertificateMetadata
	if err := json.Unmarshal(metaData, &meta); err != nil || meta.ExpiresAt <= 0 {
		return nil
	}
	expiresAt := time.Unix(0, int64(meta.ExpiresAt*float64(time.Second)))
	if time.Until(expiresAt) <= sandboxRenewalMargin {
		return nil
	}
	return cert
}

func parseSandboxCertificate(data []byte, public ssh.PublicKey) (*ssh.Certificate, error) {
	parsed, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return nil, err
	}
	cert, ok := parsed.(*ssh.Certificate)
	if !ok {
		return nil, errors.New("not an SSH certificate")
	}
	if !bytes.Equal(cert.Key.Marshal(), public.Marshal()) {
		return nil, errors.New("certificate was issued for another key")
	}
	return cert, nil
}

// saveSandboxCredential caches the credential best effort.
func saveSandboxCredential(dir, certificateFile, metaFile string, key ed25519.PrivateKey, keyIsNew bool, certificate string, expiresAt time.Time) {
	if keyIsNew {
		block, err := ssh.MarshalPrivateKey(key, sandboxKeyComment)
		if err != nil {
			return
		}
		keyPath := filepath.Join(dir, sandboxKeyFile)
		if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
			return
		}
		_ = os.Chmod(keyPath, 0o600)
	}
	if err := os.WriteFile(filepath.Join(dir, certificateFile), []byte(certificate+"\n"), 0o644); err != nil {
		return
	}
	meta, err := json.Marshal(sandboxCertificateMetadata{ExpiresAt: float64(expiresAt.UnixNano()) / float64(time.Second)})
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, metaFile), meta, 0o644)
}

// RunSandboxCommand runs command on the sandbox SSH endpoint at address as
// user, streaming its output to stdout and stderr, and returns the command's
// exit status. stdin, when not nil, is copied to the command until it ends.
// Host keys are not checked or stored: sandbox addresses are reused by other
// sandboxes. Cancelling ctx closes the connection and returns ctx's error,
// wrapped in ErrSandboxCommandInterrupted once the command has been sent.
func RunSandboxCommand(ctx context.Context, address, user string, signer ssh.Signer, command string, stdin io.Reader, stdout, stderr io.Writer, pty bool) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	config := &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         sshHandshakeTimeout,
	}
	conn, err := dialSSH(ctx, address, sandboxCommandDialLimit)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("%w: %w", ErrSSHUnreachable, err)
	}
	client, err := handshakeSSHClient(ctx, conn, address, config)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, err
	}
	defer client.Close()

	stopWatching := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stopWatching()

	session, err := client.client.NewSession()
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("failed to open SSH session: %w", err)
	}
	defer session.Close()
	if pty {
		input, ok := stdin.(*os.File)
		output, outOK := stdout.(*os.File)
		if !ok || !outOK || !term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
			return 0, errors.New("PTY requires terminal input and output")
		}
		width, height, err := term.GetSize(int(output.Fd()))
		if err != nil {
			return 0, fmt.Errorf("failed to read terminal size: %w", err)
		}
		if err := session.RequestPty("xterm-256color", height, width, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
			return 0, fmt.Errorf("failed to request PTY: %w", err)
		}
		state, err := term.MakeRaw(int(input.Fd()))
		if err != nil {
			return 0, fmt.Errorf("failed to set raw terminal mode: %w", err)
		}
		defer term.Restore(int(input.Fd()), state)
		go watchWindowSize(ctx, int(output.Fd()), session)
	}
	go startKeepalive(ctx, client.client)
	session.Stdout = stdout
	session.Stderr = stderr
	if stdin != nil {
		// Copied outside the session so a stdin that never ends cannot keep
		// Wait from returning after the command exits.
		pipe, err := session.StdinPipe()
		if err != nil {
			return 0, fmt.Errorf("failed to open SSH stdin: %w", err)
		}
		go func() {
			_, _ = io.Copy(pipe, stdin)
			_ = pipe.Close()
		}()
	}

	err = session.Run(command)
	if ctx.Err() != nil {
		return 0, fmt.Errorf("%w: %w", ErrSandboxCommandInterrupted, ctx.Err())
	}
	if err == nil {
		return 0, nil
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.Signal() != "" {
			return 0, fmt.Errorf("remote command was killed by signal %s", exitErr.Signal())
		}
		return exitErr.ExitStatus(), nil
	}
	var missingErr *ssh.ExitMissingError
	if errors.As(err, &missingErr) {
		return 0, errors.New("the connection closed before the remote command reported an exit status")
	}
	return 0, fmt.Errorf("remote command failed: %w", err)
}
