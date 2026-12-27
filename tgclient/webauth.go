package tgclient

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"telecloud/writers"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
	"telecloud/config"
)

var (
	ActiveWebAuth *WebAuth
	authMu        sync.Mutex
)

// Replace under authMu, cancel the old state without re-entering authMu.
func replaceActiveAuthLocked() *WebAuth {
	if ActiveWebAuth != nil {
		ActiveWebAuth.markCancelled(fmt.Errorf("SESSION_REPLACED"))
	}
	w := NewWebAuth()
	ActiveWebAuth = w
	return w
}

func initWebAuthClient(w *WebAuth, cfg *config.Config) (*telegram.Client, context.Context, tg.UpdateDispatcher, error) {
	authMu.Lock()
	defer authMu.Unlock()
	if ActiveWebAuth != w || w.ctx.Err() != nil {
		return nil, nil, tg.UpdateDispatcher{}, context.Canceled
	}
	if err := InitClient(cfg, false); err != nil {
		return nil, nil, tg.UpdateDispatcher{}, err
	}
	return Client, tgCtx, Dispatcher, nil
}

// Only stable error classes are shown or logged. Raw network/Telegram errors
// can contain credentials/token/phone details and must stay private.
func SetupAuthErrorCode(err error) string {
	if err == nil {
		return ""
	}
	s := strings.ToUpper(err.Error())
	for _, code := range []string{"API_ID_INVALID", "API_HASH_INVALID", "API_ID_PUBLISHED_FLOOD", "FLOOD_WAIT", "PHONE_CODE_INVALID", "PASSWORD_HASH_INVALID", "USER_CANCELLED", "SESSION_REPLACED", "QR_TIMEOUT"} {
		if strings.Contains(s, code) {
			return code
		}
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) {
		return "NETWORK_UNAVAILABLE"
	}
	for _, v := range []string{"DIAL TCP", "NETWORK IS UNREACHABLE", "NO ROUTE TO HOST", "CONNECTION REFUSED", "I/O TIMEOUT", "DEADLINE EXCEEDED", "TEMPORARY FAILURE", "CONNECTION RESET", "EOF"} {
		if strings.Contains(s, v) {
			return "NETWORK_UNAVAILABLE"
		}
	}
	return "AUTH_FAILED"
}
func GetActiveWebAuth() *WebAuth {
	authMu.Lock()
	defer authMu.Unlock()
	return ActiveWebAuth
}

func StartWebAuth(cfg *config.Config) error {
	finish, ok := writers.Acquire(writers.Telegram)
	if !ok {
		return writers.ErrFenced
	}
	authMu.Lock()
	wa := replaceActiveAuthLocked()
	authMu.Unlock()

	go func(w *WebAuth) {
		defer finish()
		log.Println("Web Auth: Initializing Telegram client...")

		client, runCtx, _, err := initWebAuthClient(w, cfg)
		if err != nil {
			log.Printf("Web Auth: InitClient failed (%s)", SetupAuthErrorCode(err))
			w.Cancel(err)
			return
		}

		log.Println("Web Auth: Client initialized, starting Run...")
		err = client.Run(runCtx, func(ctx context.Context) error {
			log.Println("Web Auth: Client connected, starting IfNecessary loop...")
			for {
				flow := auth.NewFlow(w, auth.SendCodeOptions{})
				w.SetState("verifying")
				err := client.Auth().IfNecessary(ctx, flow)
				if err == nil {
					break
				}

				errStr := err.Error()
				if strings.Contains(errStr, "PASSWORD_HASH_INVALID") || strings.Contains(errStr, "invalid password") || strings.Contains(errStr, "PASSWORD_INVALID") {
					log.Printf("Web Auth: Invalid password, retrying IfNecessary...")
					w.SetTransientErr("PASSWORD_HASH_INVALID")
					w.SetState("password_error")
					continue
				}

				if strings.Contains(errStr, "PHONE_CODE_INVALID") || strings.Contains(errStr, "invalid code") {
					log.Printf("Web Auth: Invalid OTP code, retrying IfNecessary...")
					w.SetTransientErr("PHONE_CODE_INVALID")
					w.SetState("code_error")
					continue
				}

				return err
			}
			log.Println("Web Auth: Authentication successful! Keeping connection alive for setup...")
			w.SetState("success")
			<-ctx.Done()
			return nil
		})

		if err != nil && err != context.Canceled {
			log.Printf("Web Auth: Client.Run exited (%s)", SetupAuthErrorCode(err))
			w.Cancel(err)
		} else {
			log.Println("Web Auth: Connection closed.")
		}
	}(wa)
	return nil
}

func StartQRAuth(cfg *config.Config) error {
	finish, ok := writers.Acquire(writers.Telegram)
	if !ok {
		return writers.ErrFenced
	}
	authMu.Lock()
	wa := replaceActiveAuthLocked()

	// If the userbot session is already authorized (e.g. the wizard was reloaded
	// after a successful login), do NOT tear it down with InitClient: that wipes
	// the running client, sets authorized=false and leaves the QR flow with
	// nothing to render, so the browser spins forever waiting for a token.
	// Report success instead so the wizard can move straight to the next step.
	if IsAuthorized() {
		wa.SetState("success")
		authMu.Unlock()
		log.Println("QR Auth: session already authorized, skipping QR flow")
		finish()
		return nil
	}

	wa.SetState("qr")
	authMu.Unlock()
	wa.scheduleQRDeadline(45 * time.Second)

	go func(w *WebAuth) {
		defer finish()
		log.Println("QR Auth: Initializing Telegram client...")
		client, runCtx, dispatcher, err := initWebAuthClient(w, cfg)
		if err != nil {
			log.Printf("QR Auth: InitClient failed (%s)", SetupAuthErrorCode(err))
			w.Cancel(err)
			return
		}

		log.Println("QR Auth: Client initialized, starting Run...")
		err = client.Run(runCtx, func(ctx context.Context) error {
			log.Println("QR Auth: Client connected, starting QR flow...")

			loggedIn := qrlogin.OnLoginToken(dispatcher)

			_, err := client.QR().Auth(ctx, loggedIn, func(ctx context.Context, token qrlogin.Token) error {
				log.Println("QR Auth: New token generated")
				w.SetQRURL(token.URL())
				w.SetState("qr_ready")
				return nil
			})

			// A nil error from QR().Auth means the QR was scanned and accepted and
			// the session was imported successfully. Treat it as success below.
			// (Previously this was rewritten to QR_FLOW_ENDED, which discarded a
			// successful scan and left the wizard stuck on the spinner.)
			if err != nil {
				errStr := err.Error()
				if strings.Contains(errStr, "SESSION_PASSWORD_NEEDED") || strings.Contains(errStr, "PASSWORD_HASH_INVALID") || strings.Contains(errStr, "invalid password") {
					log.Println("QR Auth: 2FA password needed or invalid password, starting retry loop...")
					for {
						w.SetState("password")
						pwd, err := w.Password(ctx)
						if err != nil {
							log.Printf("QR Auth: Failed to get password (%s)", SetupAuthErrorCode(err))
							return err
						}
						w.SetState("verifying")
						log.Println("QR Auth: Password received, submitting to Telegram...")
						_, err = client.Auth().Password(ctx, pwd)
						if err == nil {
							log.Println("QR Auth: 2FA password accepted!")
							break
						}

						innerErrStr := err.Error()
						if strings.Contains(innerErrStr, "PASSWORD_HASH_INVALID") || strings.Contains(innerErrStr, "invalid password") {
							log.Printf("QR Auth: Invalid password, requesting again...")
							// Signal error but don't exit loop
							w.SetTransientErr("PASSWORD_HASH_INVALID")
							w.SetState("password_error")
							continue
						}
						log.Printf("QR Auth: 2FA submission failed (%s)", SetupAuthErrorCode(err))
						return err
					}
				} else {
					return err
				}
			}

			log.Println("QR Auth: Authentication successful! Keeping connection alive for setup...")
			w.SetState("success")
			<-ctx.Done()
			return nil
		})

		if err != nil && err != context.Canceled {
			log.Printf("QR Auth: Client.Run exited (%s)", SetupAuthErrorCode(err))
			w.Cancel(err)
		} else {
			log.Println("QR Auth: Connection closed.")
		}
	}(wa)
	return nil
}

type WebAuth struct {
	phoneChan    chan string
	codeChan     chan string
	passwordChan chan string
	errChan      chan error
	mu           sync.RWMutex
	State        string
	QRURL        string
	QRVersion    uint64
	LastErr      error
	TransientErr string
	ctx          context.Context
	cancel       context.CancelFunc
}

func NewWebAuth() *WebAuth {
	ctx, cancel := context.WithCancel(context.Background())
	return &WebAuth{
		phoneChan:    make(chan string, 1),
		codeChan:     make(chan string, 1),
		passwordChan: make(chan string, 1),
		errChan:      make(chan error, 1),
		State:        "phone",
		ctx:          ctx,
		cancel:       cancel,
	}
}

func (w *WebAuth) Phone(ctx context.Context) (string, error) {
	log.Println("Web Auth: Requesting phone number...")
	w.SetState("phone")
	select {
	case p := <-w.phoneChan:
		log.Println("Web Auth: Received phone number")
		return p, nil
	case err := <-w.errChan:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-w.ctx.Done():
		return "", w.ctx.Err()
	}
}

func (w *WebAuth) Password(ctx context.Context) (string, error) {
	w.SetState("password")
	select {
	case p := <-w.passwordChan:
		return p, nil
	case err := <-w.errChan:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-w.ctx.Done():
		return "", w.ctx.Err()
	}
}

func (w *WebAuth) AcceptTermsOfService(ctx context.Context, tos tg.HelpTermsOfService) error {
	return nil
}

func (w *WebAuth) SignUp(ctx context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, fmt.Errorf("signup not supported")
}

func (w *WebAuth) Code(ctx context.Context, sentCode *tg.AuthSentCode) (string, error) {
	log.Println("Web Auth: Requesting OTP code...")
	w.SetState("code")
	select {
	case c := <-w.codeChan:
		log.Println("Web Auth: Received OTP code")
		return c, nil
	case err := <-w.errChan:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-w.ctx.Done():
		return "", w.ctx.Err()
	}
}

func (w *WebAuth) SetState(state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.LastErr == nil {
		w.State = state
	}
}

func (w *WebAuth) GetState() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.State
}

func (w *WebAuth) SetQRURL(url string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.LastErr == nil && w.QRURL != url {
		w.QRURL = url
		w.QRVersion++
	}
}

func (w *WebAuth) GetQRURL() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.QRURL
}

func (w *WebAuth) SetTransientErr(err string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.TransientErr = err
}

func (w *WebAuth) GetTransientErr() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.TransientErr
}

func (w *WebAuth) SubmitPhone(phone string) {
	w.SetTransientErr("")
	w.SetState("verifying")
	select {
	case <-w.phoneChan:
	default:
	}
	w.phoneChan <- phone
}

func (w *WebAuth) SubmitCode(code string) {
	w.SetTransientErr("")
	w.SetState("verifying")
	select {
	case <-w.codeChan:
	default:
	}
	w.codeChan <- code
}

func (w *WebAuth) SubmitPassword(password string) {
	w.SetTransientErr("")
	w.SetState("verifying")
	select {
	case <-w.passwordChan:
	default:
	}
	w.passwordChan <- password
}

// Snapshot avoids sharing raw QR URL or raw error with status API.
func (w *WebAuth) StatusSnapshot() (state string, version uint64, errorCode string, transient string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.QRURL != "" && w.LastErr == nil {
		version = w.QRVersion
	}
	transient = w.TransientErr
	w.TransientErr = ""
	return w.State, version, SetupAuthErrorCode(w.LastErr), transient
}
func (w *WebAuth) markCancelled(err error) bool {
	w.mu.Lock()
	if w.LastErr != nil {
		w.mu.Unlock()
		return false
	}
	w.LastErr = err
	w.State = "error"
	w.QRURL = ""
	w.mu.Unlock()
	w.cancel()
	select {
	case w.errChan <- err:
	default:
	}
	return true
}
func (w *WebAuth) Cancel(err error) {
	authMu.Lock()
	defer authMu.Unlock()
	if !w.markCancelled(err) {
		return
	}
	log.Printf("Web Auth: flow ended (%s)", SetupAuthErrorCode(err))
	// Stale worker errors must never stop a replacement authentication.
	if ActiveWebAuth == w && !IsSystemReady() {
		StopClient()
	}
}
func (w *WebAuth) scheduleQRDeadline(duration time.Duration) {
	time.AfterFunc(duration, func() {
		authMu.Lock()
		defer authMu.Unlock()
		if ActiveWebAuth != w {
			return
		}
		w.mu.Lock()
		if w.State != "qr" || w.QRURL != "" || w.LastErr != nil {
			w.mu.Unlock()
			return
		}
		err := fmt.Errorf("QR_TIMEOUT")
		w.LastErr = err
		w.State = "error"
		w.QRURL = ""
		w.mu.Unlock()
		w.cancel()
		select {
		case w.errChan <- err:
		default:
		}
		log.Println("QR Auth: token generation timed out")
		if !IsSystemReady() {
			StopClient()
		}
	})
}
