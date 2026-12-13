// Command drivelive is an opt-in, disposable-data feasibility check, not a sync CLI.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("drivelive", flag.ContinueOnError)
	flags.SetOutput(errOut)
	configPath := flags.String("oauth-config", "", "explicit path to private Google OAuth installed/web JSON")
	live := flags.Bool("live", false, "opt in to official Google endpoints")
	confirm := flags.Bool("confirm-create-disposable-folder", false, "authorize creation of a new Piclib disposable folder and generated data only")
	scenario := flags.String("scenario", "feasibility", "feasibility or full (update/rename/conflict/interruption/resume/trash on generated data only)")
	cachePath := flags.String("token-cache", "", "optional protected ephemeral grant file in an existing canonical private0700 directory outside library/backups; expires after2h")
	generatedFolder := flags.String("generated-folder", "", "reuse only an owned Piclib-generated disposable root folder")
	probeV2 := flags.Bool("probe-v2-etag", false, "explicit generated-file v2-ETag/v3-If-Match experiment; never assumes compatibility")
	requireCache := flags.Bool("require-cached-grant", false, "never start browser OAuth; require the explicitly supplied existing protected grant")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("invalid flags")
	}
	if !*live || !*confirm || *configPath == "" || flags.NArg() != 0 {
		return fmt.Errorf("requires --live --oauth-config PATH --confirm-create-disposable-folder")
	}
	if *scenario != "feasibility" && *scenario != "full" {
		return fmt.Errorf("scenario must be feasibility or full")
	}
	config, err := driveprovider.Load(*configPath)
	if err != nil {
		return err
	}
	oauth, err := driveprovider.NewOAuth(config, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var session *driveprovider.Session
	cachedFolder := ""
	if *cachePath != "" {
		session, cachedFolder, err = loadGrantCache(*cachePath, oauth)
		if err != nil {
			return err
		}
	}
	if session == nil {
		if *requireCache {
			return fmt.Errorf("existing protected cached grant required; OAuth consent will not be attempted")
		}
		session, err = consent(ctx, oauth, out)
		if err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, "PASS: restored protected ephemeral grant (credentials not printed)")
	}
	defer session.Close()
	client, err := driveprovider.New(session, nil)
	if err != nil {
		return err
	}
	if _, err := client.Identity(ctx); err != nil {
		return err
	}
	fmt.Fprintln(out, "PASS: authenticated Drive identity (not printed)")
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	intent := "live-" + hex.EncodeToString(nonce)
	rootID := cachedFolder
	if *generatedFolder != "" {
		rootID = *generatedFolder
	}
	var root driveprovider.File
	if rootID != "" {
		root, err = client.Get(ctx, rootID)
		if err != nil {
			return err
		}
		if !validGeneratedRoot(root, cachedFolder) {
			return fmt.Errorf("refusing non-generated disposable root folder")
		}
		fmt.Fprintf(out, "PASS: using approved generated root folder %s\n", root.ID)
	} else {
		rootID, err = client.GenerateID(ctx)
		if err != nil {
			return err
		}
		root, err = client.CreateFolder(ctx, rootID, "Piclib disposable feasibility "+intent, "", intent+"-folder")
		if err != nil {
			return err
		}
	}
	if *cachePath != "" {
		if err := saveGrantCache(*cachePath, session, root.ID); err != nil {
			return err
		}
		defer func() {
			if saveGrantCache(*cachePath, session, root.ID) != nil {
				fmt.Fprintln(errOut, "protected cache refresh failed; no credential details printed")
			}
		}()
	}
	folder := root
	if *cachePath != "" || *generatedFolder != "" {
		runID, err := client.GenerateID(ctx)
		if err != nil {
			return err
		}
		folder, err = client.CreateFolder(ctx, runID, "Piclib generated run "+intent, root.ID, intent+"-run-folder")
		if err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "PASS: created fresh test subfolder %s under generated root %s\n", folder.ID, root.ID)
	fileID, err := client.GenerateID(ctx)
	if err != nil {
		return err
	}
	content := make([]byte, 256<<10)
	if _, err := rand.Read(content); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	file, err := client.Upload(ctx, driveprovider.UploadRequest{
		ID: fileID, ParentID: folder.ID, Name: "generated-feasibility.bin",
		MIMEType: "application/octet-stream", Intent: intent + "-create", Content: content,
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "PASS: stable-ID resumable create and metadata hash readback")
	children, err := client.ListAll(ctx, folder.ID)
	if err != nil {
		return err
	}
	if len(children) != 1 || children[0].ID != file.ID {
		return fmt.Errorf("generated folder inventory mismatch")
	}
	fmt.Fprintln(out, "PASS: complete generated-folder inventory")
	if *probeV2 {
		if err := client.VerifyV2ConditionalMutations(ctx, file.ID); err != nil {
			fmt.Fprintln(out, "NOT PROVEN: official v2 ETag / v3 conditional mutation experiment failed; using immutable reads and create-only staging")
			fmt.Fprintln(out, stepError("v2-validator/v3-PATCH compatibility probe", err))
		} else {
			fmt.Fprintln(out, "PASS: v2 current validator accepted by v3, REAL known-old validators rejected with HTTP412; generated name restored")
			if err := client.VerifyConditionalUpload(ctx, file.ID); err != nil {
				fmt.Fprintln(out, "NOT PROVEN: stale resumable completion rejection; existing-object content writes remain disabled")
			} else {
				fmt.Fprintln(out, "PASS: real intervening edit rejected pending stale upload with HTTP412; fresh upload and immutable content verified")
			}
		}
		file, err = client.Get(ctx, file.ID)
		if err != nil {
			return err
		}
		if err := client.VerifyNativeV2ConditionalMutations(ctx, file.ID); err != nil {
			fmt.Fprintln(out, "NOT PROVEN: actual native v2 title/labels conditional PATCH; staged additions only")
			fmt.Fprintln(out, stepError("native v2 PATCH experiment", err))
		} else {
			fmt.Fprintln(out, "PASS: ACTUAL native v2 PATCH rejects REAL known-old ETags with412 and accepts current; generated name restored")
			if err := client.VerifyNativeV2DocumentCAS(ctx, file.ID); err != nil {
				fmt.Fprintln(out, "NOT PROVEN: native v2 atomic multipart manifest CAS")
				fmt.Fprintln(out, stepError("native v2 multipart document CAS experiment", err))
			} else {
				fmt.Fprintln(out, "PASS: ACTUAL native v2 single multipart PUT rejects REAL known-old ETags with412, accepts current, immutable hash verified")
			}
		}
		file, err = client.Get(ctx, file.ID)
		if err != nil {
			return stepError("post-probe metadata readback", err)
		}
	}
	data, verified, err := readGenerated(ctx, client, file.ID, int64(len(content)), out)
	if err != nil {
		return stepError("initial verified download", err)
	}
	file = verified
	if !bytes.Equal(data, content) {
		return fmt.Errorf("generated content mismatch")
	}
	if file.HeadRevisionID != "" {
		fmt.Fprintln(out, "PASS: immutable head-revision download, full hash/size proof, metadata/version before+after")
	} else {
		fmt.Fprintln(out, "PASS: bounded conditional download and size/hash verification")
	}
	if *scenario == "full" {
		if file.ETag == "" || (file.ETagSource == "v2" && !client.ConditionalUploadsVerified()) ||
			(file.ETagSource == "v2-native" && !client.NativeV2DocumentCASVerified()) {
			return stagedScenario(ctx, client, folder, file, intent, out)
		}
		return fullScenario(ctx, client, folder, file, intent, out)
	}
	fmt.Fprintln(out, "DONE: generated data retained for inspection; no existing data was accessed or mutated")
	return nil
}

func validGeneratedRoot(f driveprovider.File, cachedFolder string) bool {
	if !f.OwnedByMe || f.Trashed || f.MIMEType != driveprovider.FolderMIME || !strings.HasPrefix(f.AppProperties[driveprovider.OperationKey], "live-") {
		return false
	}
	isRoot := strings.HasPrefix(f.Name, "Piclib disposable feasibility live-") && strings.HasSuffix(f.AppProperties[driveprovider.OperationKey], "-folder")
	isChild := strings.HasPrefix(f.Name, "Piclib generated run live-") && strings.HasSuffix(f.AppProperties[driveprovider.OperationKey], "-run-folder")
	if cachedFolder == "" || f.ID == cachedFolder {
		return isRoot || isChild
	}
	return isChild && len(f.Parents) == 1 && f.Parents[0] == cachedFolder
}

type scenarioClient interface {
	generatedReader
	VerifyConditionalMutations(context.Context, string) error
	GenerateID(context.Context) (string, error)
	Upload(context.Context, driveprovider.UploadRequest) (driveprovider.File, error)
	Download(context.Context, string, string, int64) ([]byte, driveprovider.File, error)
	Rename(context.Context, string, string, string, string) (driveprovider.File, error)
	Trash(context.Context, string, string, string) (driveprovider.File, error)
	ListAll(context.Context, string) ([]driveprovider.File, error)
}

func fullScenario(ctx context.Context, client scenarioClient, folder, file driveprovider.File, intent string, out io.Writer) error {
	if err := client.VerifyConditionalMutations(ctx, file.ID); err != nil {
		return err
	}
	fmt.Fprintln(out, "PASS: actual provider stale-ETag PATCH rejected with HTTP 412")
	updated := make([]byte, 256<<10)
	if _, err := rand.Read(updated); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	file, err := client.Upload(ctx, driveprovider.UploadRequest{
		ID: file.ID, ParentID: folder.ID, Name: file.Name, MIMEType: file.MIMEType,
		Intent: intent + "-update", ETag: file.ETag, Content: updated, Update: true,
	})
	if err != nil {
		return stepError("full: conditional existing-object content update", err)
	}
	data, verified, err := readGenerated(ctx, client, file.ID, int64(len(updated)), out)
	if err != nil {
		return stepError("full: updated content download", err)
	}
	file = verified
	if !bytes.Equal(data, updated) {
		return fmt.Errorf("updated generated content mismatch")
	}
	fmt.Fprintln(out, "PASS: same-ID conditional content update and verified download")
	stale := file.ETag
	file, err = client.Rename(ctx, file.ID, file.ETag, "generated-renamed.bin", intent+"-rename")
	if err != nil {
		return stepError("full: conditional metadata rename", err)
	}
	_, err = client.Rename(ctx, file.ID, stale, "must-not-overwrite.bin", intent+"-stale")
	var classified *driveprovider.Error
	if !errors.As(err, &classified) || classified.Kind != driveprovider.Conflict {
		return fmt.Errorf("stale metadata edit was not rejected")
	}
	fmt.Fprintln(out, "PASS: metadata rename/readback and stale-edit conflict")
	resumeID, err := client.GenerateID(ctx)
	if err != nil {
		return stepError("full interruption: generate stable ID", err)
	}
	content := make([]byte, 512<<10)
	if _, err := rand.Read(content); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	capability := ""
	request := driveprovider.UploadRequest{
		ID: resumeID, ParentID: folder.ID, Name: "generated-interrupted.bin", MIMEType: "application/octet-stream",
		Intent: intent + "-interrupted", Content: content, ChunkBytes: 256 << 10,
		PersistSession: func(session string) error { capability = session; return nil },
	}
	_, err = client.Upload(ctx, request)
	if !errors.As(err, &classified) || classified.Kind != driveprovider.Incomplete || classified.Status != 308 || capability == "" {
		return stepError("full interruption: expected partial HTTP308", err)
	}
	fmt.Fprintln(out, "PASS: generated partial HTTP308 checkpoint; resuming SAME session and stable ID")
	request.SessionURL, request.ChunkBytes, request.PersistSession = capability, 0, nil
	resumed, err := client.Upload(ctx, request)
	capability, request.SessionURL = "", ""
	if err != nil {
		return stepError("full interruption: status and suffix resume", err)
	}
	data, resumed, err = readGenerated(ctx, client, resumed.ID, int64(len(content)), out)
	if err != nil {
		return stepError("full interruption: immutable proof", err)
	}
	if !bytes.Equal(data, content) || resumed.ID != resumeID {
		return fmt.Errorf("resumed generated content/ID mismatch")
	}
	fmt.Fprintln(out, "PASS: 256 KiB partial upload, interruption, status probe, same-ID suffix resume and verified download")
	for _, generated := range []driveprovider.File{file, resumed} {
		current, err := client.Get(ctx, generated.ID)
		if err != nil {
			return stepError("full: fresh generated-only trash review", err)
		}
		if current.Name != generated.Name || current.Size != generated.Size || current.MD5Checksum != generated.MD5Checksum {
			return fmt.Errorf("generated trash target differs from created data")
		}
		trashed, err := client.Trash(ctx, current.ID, current.ETag, intent+"-trash-"+current.ID)
		if err != nil {
			return stepError("full: conditional generated-only trash and readback", err)
		}
		if !trashed.Trashed {
			return fmt.Errorf("generated trash readback mismatch")
		}
	}
	children, err := client.ListAll(ctx, folder.ID)
	if err != nil {
		return err
	}
	if len(children) != 0 {
		return fmt.Errorf("trashed generated files still in untrashed inventory")
	}
	fmt.Fprintln(out, "PASS: conditional trash/readback and complete empty untrashed inventory")
	fmt.Fprintln(out, "DONE: generated files are in Trash; disposable folder retained; no existing data accessed or mutated")
	return nil
}

func consent(ctx context.Context, oauth *driveprovider.OAuth, out io.Writer) (*driveprovider.Session, error) {
	flow, authURL, err := oauth.Begin()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:8080")
	if err != nil {
		return nil, fmt.Errorf("localhost:8080 is unavailable; stop the application before running drivelive")
	}
	type result struct {
		session *driveprovider.Session
		err     error
	}
	results := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.Method != http.MethodGet || r.Host != "localhost:8080" || len(r.URL.RawQuery) > 16384 {
			http.Error(w, "Invalid callback", http.StatusBadRequest)
			return
		}
		session, err := flow.Complete(ctx, r.URL.Query())
		if err != nil {
			http.Error(w, "Authorization failed", http.StatusBadRequest)
			return
		}
		select {
		case results <- result{session: session}:
			fmt.Fprintln(w, "Authorization received. You may close this window.")
		default:
			session.Close()
			http.Error(w, "Authorization already received", http.StatusConflict)
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, MaxHeaderBytes: 16 << 10}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	defer server.Close()
	fmt.Fprintln(out, "Open this authorization URL in your browser (no tokens will be printed):")
	fmt.Fprintln(out, authURL)
	select {
	case got := <-results:
		return got.session, got.err
	case <-ctx.Done():
		return nil, fmt.Errorf("authorization deadline reached or interrupted")
	case <-serveErr:
		return nil, fmt.Errorf("callback listener stopped")
	}
}
