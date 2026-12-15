package monolith

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/BroLabel/brosettlement-mpc-co-signer/internal/strictjson"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxAttempts              = 3
	maxTerminalResponseBytes = 8 << 10
)

type BuildIdentity struct {
	Version  string
	Revision string
}

type Client struct {
	buildIdentity BuildIdentity
	baseURL       string
	keyID         string
	privateKey    ed25519.PrivateKey
	httpClient    *http.Client
}

var (
	ErrAlreadyClaimed      = errors.New("intent already claimed")
	ErrNotFound            = errors.New("intent not found")
	ErrClaimOutcomeUnknown = errors.New("claim outcome unknown")
	ErrTerminalConflict    = errors.New("terminal result conflict")
)

type ResultConflictError struct {
	AuthoritativeStatus string
}

func (e *ResultConflictError) Error() string { return ErrTerminalConflict.Error() }
func (e *ResultConflictError) Unwrap() error { return ErrTerminalConflict }

func New(baseURL, keyID string, privateKey ed25519.PrivateKey, timeout time.Duration, identity ...BuildIdentity) *Client {
	client := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		keyID:      keyID,
		privateKey: privateKey,
		httpClient: &http.Client{Timeout: timeout},
	}
	if len(identity) > 0 {
		client.buildIdentity = identity[0]
	}
	return client
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	path string,
	payload any,
	idempotencyKey string,
	out any,
	expectedStatus int,
) error {
	return c.doJSONAttempts(ctx, method, path, payload, idempotencyKey, out, expectedStatus, maxAttempts)
}

func (c *Client) doJSONAttempts(ctx context.Context, method, path string, payload any, idempotencyKey string, out any, expectedStatus, attempts int) error {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		req, err := c.newRequest(ctx, method, path, body)
		if err != nil {
			return err
		}
		if idempotencyKey != "" {
			req.Header.Set("X-Idempotency-Key", idempotencyKey)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if attempt < attempts && isRetryable(err) {
				time.Sleep(backoff(attempt))
				continue
			}
			return lastErr
		}

		var reader io.Reader = resp.Body
		claimResponse := strings.HasPrefix(path, "/api/v2/co-signer/intents/sign/") && strings.HasSuffix(path, "/claim")
		if claimResponse {
			reader = io.LimitReader(resp.Body, 128*1024+1)
		}
		respBody, readErr := io.ReadAll(reader)
		if claimResponse && (len(respBody) > 128*1024 || !utf8.Valid(respBody)) {
			readErr = ErrClaimEnvelopeInvalid
		}
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if claimResponse {
				lastErr = errors.Join(ErrClaimOutcomeUnknown, ErrClaimEnvelopeInvalid, readErr)
			}
			if attempt < attempts {
				time.Sleep(backoff(attempt))
				continue
			}
			return lastErr
		}

		if resp.StatusCode >= 500 {
			lastErr = &httpStatusError{statusCode: resp.StatusCode, body: string(respBody)}
			if attempt < attempts {
				time.Sleep(backoff(attempt))
				continue
			}
			return lastErr
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &httpStatusError{statusCode: resp.StatusCode, body: string(respBody)}
		}
		if expectedStatus != 0 && resp.StatusCode != expectedStatus {
			return &httpStatusError{statusCode: resp.StatusCode, body: string(respBody)}
		}

		if out == nil || len(respBody) == 0 {
			return nil
		}
		if err := strictjson.DecodeClosed(respBody, out); err != nil {
			if claimResponse {
				return errors.Join(ErrClaimOutcomeUnknown, ErrClaimEnvelopeInvalid, err)
			}
			return err
		}
		if observer, ok := out.(interface {
			retainExactResponseFields([]byte) error
		}); ok {
			if err := observer.retainExactResponseFields(respBody); err != nil {
				if claimResponse {
					return errors.Join(ErrClaimOutcomeUnknown, ErrClaimEnvelopeInvalid, err)
				}
				return err
			}
		}
		return nil
	}

	if lastErr != nil {
		return lastErr
	}
	return errors.New("request failed")
}

func (c *Client) newRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	requestURL := c.baseURL + path

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, requestURL, reader)
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.signRequest(req, body)
}

func (c *Client) signRequest(req *http.Request, body []byte) (*http.Request, error) {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce, err := newNonce()
	if err != nil {
		return nil, err
	}
	bodyHash := ""
	if len(body) > 0 {
		sum := sha256.Sum256(body)
		bodyHash = hex.EncodeToString(sum[:])
		req.Header.Set("X-Api-Body-Hash", bodyHash)
	}

	canonical := strings.Join([]string{
		strings.ToUpper(req.Method),
		req.URL.RequestURI(),
		bodyHash,
		timestamp,
		nonce,
		c.keyID,
	}, "\n")
	signature := ed25519.Sign(c.privateKey, []byte(canonical))

	req.Header.Set("X-Api-Key-Id", c.keyID)
	req.Header.Set("X-Api-Timestamp", timestamp)
	req.Header.Set("X-Api-Nonce", nonce)
	req.Header.Set("X-Api-Signature", base64.StdEncoding.EncodeToString(signature))
	return req, nil
}

func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type httpStatusError struct {
	statusCode int
	body       string
}

func (e *httpStatusError) Error() string {
	if e.body == "" {
		return fmt.Sprintf("http status %d", e.statusCode)
	}
	return fmt.Sprintf("http status %d: %s", e.statusCode, e.body)
}

func statusCode(err error) int {
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) {
		return statusErr.statusCode
	}
	return 0
}

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	return true
}

func isAmbiguous(err error) bool {
	if err == nil {
		return false
	}
	if statusCode(err) != 0 {
		return false
	}
	return !errors.Is(err, context.Canceled)
}

func backoff(attempt int) time.Duration {
	if attempt < 1 {
		return 0
	}
	return time.Duration(1<<(attempt-1)) * 10 * time.Millisecond
}
