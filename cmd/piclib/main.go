package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/otuschhoff/piclib"
	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/drivesync"
	"github.com/otuschhoff/piclib/internal/faceai"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/importers/apple"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/prototype"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
	"github.com/otuschhoff/piclib/internal/statistics"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, apple.ErrUnsupported) {
			slog.Warn("Apple inspection completed with unsupported compatibility", "error", err)
			os.Exit(2)
		}
		slog.Error("Piclib stopped", "error", err)
		os.Exit(1)
	}
}

func run() (result error) {
	if len(os.Args) > 1 && os.Args[1] == "--internal-face-worker" {
		if len(os.Args) != 3 {
			return fmt.Errorf("invalid internal inference worker arguments")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		return faceai.Worker(ctx, os.Args[2], os.Stdin, os.Stdout)
	}
	options, err := bootstrap.Parse(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if options.Version {
		fmt.Printf("piclib %s\n", bootstrap.Version) //nolint:forbidigo // intentional CLI --version stdout output
		return nil
	}
	if options.UsersList || options.UserName != "" {
		return administerUsers(options, os.Stdin, os.Stdout)
	}
	if options.AccessList || options.AccessTokenIssue != "" || options.AccessTokenRotate != "" || options.AccessTokenRevoke != "" || options.AccessDeviceRevoke != "" || options.RemoteSessionMaxAge != "" {
		return administerAccess(options, os.Stdout)
	}
	if options.RestoreBackup != "" || options.RestorePortable != "" {
		return restore(options)
	}
	if options.InspectApple != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return apple.WriteReport(ctx, options.InspectApple, options.AppleClosedCopy, os.Stdout)
	}
	if options.Inspect != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return inspect(ctx, options)
	}
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	mode := bootstrap.Resolve(options.Mode, runtime.GOOS, os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY"))
	if (options.SmokeTest || options.GridSmoke || options.BrowseSmoke) && mode != "desktop" {
		return fmt.Errorf("native smoke test requires desktop mode")
	}
	if options.Library == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("locate default library state: %w", err)
		}
		options.Library = filepath.Join(configDir, "piclib", "library")
	}
	catalogStore, err := catalog.Open(ctx, options.Library)
	if err != nil {
		return err
	}
	assets, err := piclib.Frontend()
	if err != nil {
		return errors.Join(err, catalogStore.Close())
	}
	host := runtimehost.New(assets, options.Library, options.Listen, options.SmokeTest || options.BrowseSmoke)
	host.SetCatalog(catalogStore)
	host.SetServerConfig(options.Server)
	if options.Prototype != "" {
		tools, err := imaging.New()
		if err != nil {
			return errors.Join(err, catalogStore.Close())
		}
		library, err := prototype.Load(ctx, options.Prototype, options.PrototypeCount, func(ctx context.Context, path string) ([]byte, error) {
			preview, err := tools.Render(ctx, path, 1024, true)
			return preview.JPEG, err
		})
		if err != nil {
			return errors.Join(err, catalogStore.Close())
		}
		library.Smoke = options.GridSmoke
		host.SetPrototype(library)
	}
	var once sync.Once
	var scheduler *jobs.Engine
	if options.Prototype == "" && !options.SmokeTest {
		if err := jobs.ConfigureRoots(ctx, catalogStore, options.Library, options.RevokeRoots, options.AuthorizeRoots); err != nil {
			return errors.Join(fmt.Errorf("configure source roots: %w", err), catalogStore.Close())
		}
		var toolsOnce sync.Once
		var scanner *scanning.Service
		var tools *imaging.Tools
		var toolsErr error
		getTools := func() (*imaging.Tools, error) {
			toolsOnce.Do(func() {
				tools, toolsErr = imaging.New()
				if toolsErr == nil {
					tools.ResourceReleased = scanner.NotifyThumbnailIdle
				}
			})
			return tools, toolsErr
		}
		inspect := func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
			tools, err := getTools()
			if err != nil {
				slog.Error("image tools unavailable", "error", err)
				return catalog.Extraction{}, &source.Failure{Code: "imaging_unavailable"}
			}
			info, err := tools.ReadFileInfo(ctx, file)
			if err != nil {
				slog.Warn("image inspection failed", "error", err)
				var rawFailure *imaging.DecodeError
				if errors.As(err, &rawFailure) {
					return catalog.Extraction{}, &source.Failure{Code: rawFailure.Code}
				}
				return catalog.Extraction{}, &source.Failure{Code: "image_metadata_failed"}
			}
			if info.MetadataError != "" {
				slog.Warn("embedded metadata unavailable", "error", info.MetadataError)
				if info.Raw != nil {
					data, err := json.Marshal(struct {
						Raw           *imaging.RawInfo `json:"raw"`
						MetadataError string           `json:"metadataError"`
					}{info.Raw, info.MetadataError})
					return catalog.Extraction{Format: "orf", Width: info.Width, Height: info.Height, Metadata: data, Warnings: []string{"embedded_metadata_failed: source tags could not be interpreted; RAW capabilities retained; rendering remains strict"}}, err
				}
				return catalog.Extraction{Format: strings.ToLower(info.Format), Width: info.Width, Height: info.Height, Metadata: json.RawMessage("null"), Warnings: []string{"embedded_metadata_failed: source tags could not be interpreted; thumbnail rendering remains strict"}}, nil
			}
			data, err := json.Marshal(struct {
				metadata.Result
				Raw *imaging.RawInfo `json:"raw,omitempty"`
			}{info.Metadata, info.Raw})
			return catalog.Extraction{Format: strings.ToLower(info.Format), Width: info.Width, Height: info.Height, Metadata: data, Warnings: info.Metadata.Warnings}, err
		}
		scanner = scanning.New(catalogStore, inspect)
		render := func(edge int) scanning.Renderer {
			return func(ctx context.Context, file *os.File) ([]byte, string, error) {
				tools, err := getTools()
				if err != nil {
					return nil, "", &source.Failure{Code: "imaging_unavailable"}
				}
				preview, err := tools.RenderFile(ctx, file, edge, false)
				if err != nil {
					return nil, "", err
				}
				data, err := json.Marshal(preview.Provenance)
				return preview.JPEG, string(data), err
			}
		}
		scanner.Render = render(320)
		scanner.RenderPreview = render(1280)
		fileOperations := &operations.Engine{Store: catalogStore, Library: options.Library}
		host.SetOperations(fileOperations)
		drive, err := drivesync.New(drivesync.Config{
			Store: catalogStore, Library: options.Library, OAuthConfigPath: options.DriveOAuthConfig,
			OAuthRedirectURI: options.DriveOAuthRedirectURI,
			SecretDirectory:  options.DriveSecretDirectory,
			Operations:       fileOperations,
			Inspect: func(ctx context.Context, root source.Root, path string, signature source.Signature) (extraction catalog.Extraction, err error) {
				var verifier source.Verifier
				err = verifier.WithFile(ctx, root, path, signature, func(file *os.File) error {
					var inspectErr error
					extraction, inspectErr = inspect(ctx, file)
					return inspectErr
				})
				return extraction, err
			},
		})
		if err != nil {
			return errors.Join(fmt.Errorf("configure Drive synchronization: %w", err), catalogStore.Close())
		}
		host.SetDrive(drive)
		if err := host.StartDriveCallback(drive.OAuthRedirectURI(), mode == "server" || options.Serve); err != nil {
			return errors.Join(err, host.Close(), catalogStore.Close())
		}
		localAI := &faceai.Service{Store: catalogStore, Scanner: scanner, Library: options.Library}
		scheduler, err = jobs.New(ctx, catalogStore, options.Library, host.InvalidateJobs, scanner.Handler(), fileOperations.Handler(), localAI.Handler(), host.Preservation().ExportHandler(), drive.Handler())
		if err != nil {
			return errors.Join(err, host.Close(), catalogStore.Close())
		}
		host.SetJobs(scheduler)
		host.SetAI(localAI)
		scanner.Bind(scheduler)
		host.SetScanner(scanner)
		if err := scanner.StartThumbnailWarming(ctx); err != nil {
			return errors.Join(err, host.Close(), scheduler.Close(), catalogStore.Close())
		}
		go func() {
			select {
			case err := <-scheduler.Errors:
				select {
				case host.Errors <- runtimehost.ListenerError{Desktop: true, Err: err}:
				case <-ctx.Done():
				}
			case <-ctx.Done():
			}
		}()
	}
	var cleanupErr error
	accounting, err := statistics.New(statistics.Config{
		Store:            catalogStore,
		DriveConfigured:  options.Prototype == "" && !options.SmokeTest && options.DriveOAuthConfig != "",
		ObserveAuxiliary: statistics.LibraryAuxiliary(options.Library, catalogStore),
		Changed:          host.InvalidateJobs,
	})
	if err != nil {
		var schedulerErr error
		if scheduler != nil {
			schedulerErr = scheduler.Close()
		}
		return errors.Join(fmt.Errorf("configure library statistics: %w", err), host.Close(), schedulerErr, catalogStore.Close())
	}
	host.SetStatistics(accounting)
	cleanup := func() {
		once.Do(func() {
			cleanupErr = host.Close()
			if scheduler != nil {
				cleanupErr = errors.Join(cleanupErr, scheduler.Close())
			}
			cleanupErr = errors.Join(cleanupErr, catalogStore.Close())
		})
	}
	defer func() {
		cleanup()
		result = errors.Join(result, cleanupErr)
	}()
	slog.Info("runtime mode selected", "mode", mode)
	if mode == "server" {
		if err := host.StartBrowser(options.Listen); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case failure := <-host.Errors:
			return failure.Err
		}
		return nil
	}
	if options.Serve {
		if err := host.StartBrowser(options.Listen); err != nil {
			// A browser bind failure must not discard the desktop session.
			slog.Error("browser access unavailable; desktop will continue", "error", err)
		}
	}
	url, err := host.StartDesktop()
	if err != nil {
		return err
	}
	var ready, complete, failed atomic.Bool
	watchCtx, stopWatcher := context.WithCancel(context.Background())
	defer stopWatcher()
	app := application.New(application.Options{
		Name: "Piclib", Description: "Personal photo library",
		DisableDefaultSignalHandler: true,
		Mac:                         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		OnShutdown: func() {
			stopWatcher()
			cleanup()
		},
		PostShutdown: func() {
			if cleanupErr != nil || failed.Load() {
				slog.Error("runtime shutdown failed", "error", cleanupErr)
				os.Exit(1)
			}
			if (options.SmokeTest || options.GridSmoke || options.BrowseSmoke) && (!ready.Load() || !complete.Load()) {
				slog.Error("GUI smoke exited before completing shared transport and lifecycle checks")
				os.Exit(1)
			}
		},
	})
	height := 850
	if options.GridSmoke {
		height = 640
	}
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "piclib", Title: "Piclib", Width: 1100, Height: height, URL: url,
		EnableFileDrop: !options.SmokeTest || options.Prototype != "",
	})
	recordFiles := func(paths []string, source string) {
		if options.Prototype == "" {
			if err := host.RecordImportIntent(paths, source); err != nil {
				slog.Warn("native import intent", "error", err)
				app.Dialog.Error().SetMessage(err.Error()).Show()
			}
			return
		}
		names := make([]string, 0, len(paths))
		for _, path := range paths {
			names = append(names, filepath.Base(path))
		}
		if err := host.PrototypeFiles(names, source); err != nil {
			slog.Error("prototype file intent", "error", err)
			app.Dialog.Error().SetMessage(err.Error()).Show()
		}
	}
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		recordFiles(event.Context().DroppedFiles(), "native desktop drop")
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		if !host.RequestClose() {
			go app.Quit()
		}
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		window.Show()
	})
	enrollmentRequests := make(chan runtimehost.DesktopConnectionDTO, 1)
	host.SetActions(runtimehost.Actions{
		OpenOAuthURL: app.Browser.OpenURL,
		ConnectionRequested: func(request runtimehost.DesktopConnectionDTO) {
			window.Show()
			if options.BrowseSmoke && options.Serve && request.Label == "Phase 20 native acceptance browser" {
				select {
				case enrollmentRequests <- request:
				default:
					slog.Error("native enrollment acceptance received an unexpected additional request")
					failed.Store(true)
					app.Quit()
				}
			}
		},
		LibraryFailure: func(message string) {
			failed.Store(true)
			slog.Error("production library check failed", "error", message)
			app.Quit()
		},
		ChooseFiles: func() {
			paths, err := app.Dialog.OpenFile().AttachToWindow(window).CanChooseFiles(true).CanChooseDirectories(false).SetTitle("Import intent only - files will not be read or imported").PromptForMultipleSelection()
			if err != nil {
				slog.Error("prototype file chooser", "error", err)
				app.Dialog.Error().SetMessage(err.Error()).Show()
				return
			}
			if len(paths) > 0 {
				recordFiles(paths, "native chooser")
			}
		},
		ChooseFolder: func() (string, error) {
			selected, err := app.Dialog.OpenFile().AttachToWindow(window).CanChooseFiles(false).CanChooseDirectories(true).CanCreateDirectories(true).SetTitle("Choose or create a photo folder").PromptForSingleSelection()
			if err != nil {
				return "", err
			}
			return selected, nil
		},
		GridResult: func(report runtimehost.GridReport, err error) {
			data, encodeErr := json.Marshal(report)
			if err != nil || encodeErr != nil {
				failed.Store(true)
				slog.Error("grid decision gate", "error", errors.Join(err, encodeErr))
			}
			fmt.Printf("PICLIB_GRID_REPORT %s\n", data) //nolint:forbidigo // intentional machine-parsed test protocol marker
			complete.Store(err == nil && encodeErr == nil)
			app.Quit()
		},
		Ready: func() {
			if ready.CompareAndSwap(false, true) {
				slog.Info("desktop frontend ready")
				if options.BrowseSmoke && options.Serve {
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
						defer cancel()
						if err := enrollmentBrowserCheck(ctx, host.State(true).Browser.URL, enrollmentRequests); err != nil {
							failed.Store(true)
							slog.Error("native enrollment acceptance failed", "error", err)
							app.Quit()
							return
						}
						fmt.Println("PICLIB_ENROLLMENT_COMPLETE") //nolint:forbidigo // intentional machine-parsed test protocol marker
					}()
				}
				if options.SmokeTest {
					fmt.Println("PICLIB_GUI_READY") //nolint:forbidigo // intentional machine-parsed test protocol marker
				}
			}
		},
		RequestClose: func() { window.Close() },
		Keep: func() {
			window.Hide()
			if options.SmokeTest {
				fmt.Println("PICLIB_GUI_KEEP_RUNNING")
			}
		},
		Quit: func() {
			complete.Store(true)
			if options.BrowseSmoke {
				fmt.Println("PICLIB_LIBRARY_COMPLETE")
			}
			if options.SmokeTest {
				fmt.Println("PICLIB_GUI_COMPLETE")
			}
			app.Quit()
		},
	})
	if options.GridSmoke {
		timer := time.AfterFunc(50*time.Second, func() { failed.Store(true); slog.Error("grid gate timed out"); app.Quit() })
		defer timer.Stop()
	}
	if options.BrowseSmoke {
		timer := time.AfterFunc(95*time.Second, func() { failed.Store(true); slog.Error("production library smoke timed out"); app.Quit() })
		defer timer.Stop()
	}
	if options.SmokeTest {
		timer := time.AfterFunc(35*time.Second, func() {
			slog.Error("GUI smoke timed out waiting for shared transport/lifecycle completion")
			app.Quit()
		})
		defer timer.Stop()
	}
	started := make(chan struct{})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		close(started)
	})
	go func() {
		select {
		case <-started:
		case <-watchCtx.Done():
			return
		}
		for {
			select {
			case <-ctx.Done():
				if watchCtx.Err() != nil {
					return
				}
				app.Quit()
				return
			case <-watchCtx.Done():
				return
			case failure := <-host.Errors:
				if failure.Desktop {
					slog.Error("desktop transport failed", "error", failure.Err)
					failed.Store(true)
					app.Quit()
					return
				}
			}
		}
	}()
	slog.Info("initializing native desktop host")
	if err := app.Run(); err != nil {
		return fmt.Errorf("run desktop (use --server for headless operation): %w", err)
	}
	return nil
}
