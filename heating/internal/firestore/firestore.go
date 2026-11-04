// Package firestore is a small client for the Firebase Auth and Cloud
// Firestore REST APIs: enough for a device to sign in as itself, read and
// patch documents, and append to arrays, with the standard library only.
// Google's Go SDK would add megabytes to a router's binary.
package firestore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Client struct {
	Project, APIKey string
	Email, Password string
	HTTP            *http.Client
	// The services' addresses; tests point them at a fake.
	AuthURL, TokenURL, BaseURL string

	mu      sync.Mutex
	uid     string
	idToken string
	refresh string
	expires time.Time
	skew    time.Duration // the server's clock minus ours, from the last answer
	skewAt  time.Time
}

func New(project, apiKey, email, password string) *Client {
	return &Client{
		Project: project, APIKey: apiKey, Email: email, Password: password,
		HTTP:     &http.Client{Timeout: 30 * time.Second},
		AuthURL:  "https://identitytoolkit.googleapis.com/v1/accounts:",
		TokenURL: "https://securetoken.googleapis.com/v1/token",
		BaseURL:  "https://firestore.googleapis.com/v1/",
	}
}

// Error is an error answer from one of the services.
type Error struct {
	Code    int
	Status  string
	Message string
}

func (e *Error) Error() string {
	if e.Status == "" {
		return fmt.Sprintf("HTTP %d: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Status, e.Message)
}

func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == http.StatusNotFound
}

// do sends a JSON request and decodes the answer into out (if not nil).
func (c *Client) do(ctx context.Context, method, u string, body, out any, auth bool) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth {
		tok, err := c.token(ctx)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if d, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		c.mu.Lock()
		c.skew, c.skewAt = time.Until(d), time.Now()
		c.mu.Unlock()
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		json.Unmarshal(b, &e)
		if e.Error.Message == "" {
			e.Error.Message = strings.TrimSpace(string(b))
		}
		return &Error{resp.StatusCode, e.Error.Status, e.Error.Message}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type authAnswer struct {
	LocalID      string `json:"localId"`
	IDToken      string `json:"idToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    string `json:"expiresIn"`
}

func (c *Client) keep(a authAnswer) {
	secs, _ := strconv.Atoi(a.ExpiresIn)
	c.mu.Lock()
	c.uid, c.idToken, c.refresh = a.LocalID, a.IDToken, a.RefreshToken
	c.expires = time.Now().Add(time.Duration(secs) * time.Second)
	c.mu.Unlock()
}

// SignUp creates the account (Email, Password) and signs in with it.
func (c *Client) SignUp(ctx context.Context) error {
	var a authAnswer
	err := c.do(ctx, "POST", c.AuthURL+"signUp?key="+url.QueryEscape(c.APIKey),
		map[string]any{"email": c.Email, "password": c.Password, "returnSecureToken": true}, &a, false)
	if err == nil {
		c.keep(a)
	}
	return err
}

// SignIn signs in with Email and Password.
func (c *Client) SignIn(ctx context.Context) error {
	var a authAnswer
	err := c.do(ctx, "POST", c.AuthURL+"signInWithPassword?key="+url.QueryEscape(c.APIKey),
		map[string]any{"email": c.Email, "password": c.Password, "returnSecureToken": true}, &a, false)
	if err == nil {
		c.keep(a)
	}
	return err
}

// token returns a valid ID token, signing in or refreshing as needed.
func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	tok, refresh, fresh := c.idToken, c.refresh, time.Until(c.expires) > 5*time.Minute
	c.mu.Unlock()
	if tok != "" && fresh {
		return tok, nil
	}
	if refresh == "" {
		if err := c.SignIn(ctx); err != nil {
			return "", err
		}
	} else {
		var a struct {
			IDToken      string `json:"id_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    string `json:"expires_in"`
			UserID       string `json:"user_id"`
		}
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
		req, err := http.NewRequestWithContext(ctx, "POST", c.TokenURL+"?key="+url.QueryEscape(c.APIKey), strings.NewReader(form.Encode()))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return "", err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			c.mu.Lock()
			c.refresh = "" // sign in afresh next time
			c.mu.Unlock()
			return "", &Error{Code: resp.StatusCode, Message: strings.TrimSpace(string(b))}
		}
		if err := json.Unmarshal(b, &a); err != nil {
			return "", err
		}
		c.keep(authAnswer{a.UserID, a.IDToken, a.RefreshToken, a.ExpiresIn})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.idToken, nil
}

// Ready signs in if needed and returns the account's user ID.
func (c *Client) Ready(ctx context.Context) (string, error) {
	if _, err := c.token(ctx); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.uid, nil
}

// Skew is the server's clock minus ours, from an answer in the last hour.
func (c *Client) Skew() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.skew, !c.skewAt.IsZero() && time.Since(c.skewAt) < time.Hour
}

func (c *Client) docName(path string) string {
	return "projects/" + c.Project + "/databases/(default)/documents/" + path
}

func (c *Client) docURL(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return c.BaseURL + c.docName(strings.Join(segs, "/"))
}

type document struct {
	Name   string         `json:"name,omitempty"`
	Fields map[string]any `json:"fields"`
}

// Get reads a document, only the given fields if any are named.
func (c *Client) Get(ctx context.Context, path string, fields ...string) (map[string]any, error) {
	q := url.Values{"mask.fieldPaths": fields}
	var d struct {
		Fields map[string]map[string]any `json:"fields"`
	}
	if err := c.do(ctx, "GET", c.docURL(path)+"?"+q.Encode(), nil, &d, true); err != nil {
		return nil, err
	}
	return decodeFields(d.Fields), nil
}

// Patch writes fields into a document. With a mask, only the masked field
// paths change, and a masked path missing from fields is deleted; without
// one, the document is replaced. exists, if set, makes the write fail
// unless the document does (true) or does not (false) exist already.
func (c *Client) Patch(ctx context.Context, path string, fields map[string]any, mask []string, exists *bool) error {
	q := url.Values{"updateMask.fieldPaths": mask, "mask.fieldPaths": {"__none"}} // the answer echoes no fields
	if exists != nil {
		q.Set("currentDocument.exists", strconv.FormatBool(*exists))
	}
	return c.do(ctx, "PATCH", c.docURL(path)+"?"+q.Encode(), document{Fields: encodeFields(fields)}, nil, true)
}

// Append adds values to the array field, skipping any it already holds, and
// sets the other fields given; the document is created if needed.
func (c *Client) Append(ctx context.Context, path, field string, values []any, set map[string]any) error {
	mask := make([]string, 0, len(set))
	for k := range set {
		mask = append(mask, FieldPath(k))
	}
	vals := make([]any, len(values))
	for i, v := range values {
		vals[i] = encode(v)
	}
	write := map[string]any{
		"update":     document{Name: c.docName(path), Fields: encodeFields(set)},
		"updateMask": map[string]any{"fieldPaths": mask},
		"updateTransforms": []any{map[string]any{
			"fieldPath":             FieldPath(field),
			"appendMissingElements": map[string]any{"values": vals},
		}},
	}
	return c.do(ctx, "POST", c.BaseURL+"projects/"+c.Project+"/databases/(default)/documents:commit",
		map[string]any{"writes": []any{write}}, nil, true)
}

var simpleField = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)

// FieldPath joins field names into a field path, quoting those that need it.
func FieldPath(names ...string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		if !simpleField.MatchString(n) {
			out[i] = "`" + strings.NewReplacer(`\`, `\\`, "`", "\\`").Replace(n) + "`"
		}
	}
	return strings.Join(out, ".")
}

// encode turns a Go value into a Firestore value.
func encode(v any) map[string]any {
	switch x := v.(type) {
	case nil:
		return map[string]any{"nullValue": nil}
	case bool:
		return map[string]any{"booleanValue": x}
	case int:
		return map[string]any{"integerValue": strconv.Itoa(x)}
	case int64:
		return map[string]any{"integerValue": strconv.FormatInt(x, 10)}
	case float64:
		return map[string]any{"doubleValue": x}
	case string:
		return map[string]any{"stringValue": x}
	case time.Time:
		return map[string]any{"timestampValue": x.UTC().Format(time.RFC3339Nano)}
	case []string:
		vals := make([]any, len(x))
		for i, s := range x {
			vals[i] = encode(s)
		}
		return map[string]any{"arrayValue": map[string]any{"values": vals}}
	case []any:
		vals := make([]any, len(x))
		for i, e := range x {
			vals[i] = encode(e)
		}
		return map[string]any{"arrayValue": map[string]any{"values": vals}}
	case map[string]any:
		return map[string]any{"mapValue": map[string]any{"fields": encodeFields(x)}}
	}
	panic(fmt.Sprintf("firestore: cannot encode %T", v))
}

func encodeFields(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = encode(v)
	}
	return out
}

// decode turns a Firestore value into string, bool, int64, float64,
// time.Time, []any, map[string]any or nil.
func decode(v map[string]any) any {
	for k, x := range v {
		switch k {
		case "stringValue":
			s, _ := x.(string)
			return s
		case "booleanValue":
			b, _ := x.(bool)
			return b
		case "integerValue":
			s, _ := x.(string)
			n, _ := strconv.ParseInt(s, 10, 64)
			return n
		case "doubleValue":
			f, _ := x.(float64)
			return f
		case "timestampValue":
			s, _ := x.(string)
			t, _ := time.Parse(time.RFC3339Nano, s)
			return t
		case "mapValue":
			m, _ := x.(map[string]any)
			f, _ := m["fields"].(map[string]any)
			out := make(map[string]any, len(f))
			for name, fv := range f {
				if fm, ok := fv.(map[string]any); ok {
					out[name] = decode(fm)
				}
			}
			return out
		case "arrayValue":
			m, _ := x.(map[string]any)
			vals, _ := m["values"].([]any)
			out := make([]any, 0, len(vals))
			for _, e := range vals {
				if em, ok := e.(map[string]any); ok {
					out = append(out, decode(em))
				}
			}
			return out
		}
	}
	return nil
}

func decodeFields(f map[string]map[string]any) map[string]any {
	out := make(map[string]any, len(f))
	for k, v := range f {
		out[k] = decode(v)
	}
	return out
}
