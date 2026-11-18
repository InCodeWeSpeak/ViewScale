// Outbound: a call to another service: a sign-in provider. Each is answered
// within five seconds and read to 64 KB at most, so one that never answers or never stops cannot
// hold or fill the app server that serves everybody else.

package common

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	wait         = 5 * time.Second
	outboundMost = 64 << 10
)

// A redirect goes only to https, whoever is called.
func httpsOnly(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 5 {
		return errors.New("a redirect off https")
	}
	return nil
}

var client = &http.Client{Timeout: wait, CheckRedirect: httpsOnly}

// Outbound is the client for every call to another service.
func Outbound() OutboundCaller { return OutboundCaller{client} }

// OutboundCaller makes calls with one client.
type OutboundCaller struct{ c *http.Client }

// ErrNoAnswer is a service that did not answer in time, could not be
// reached, or said too much.
var ErrNoAnswer = errors.New("no answer")

// OutboundAnswer is what a service said: whether it was a 2xx, and its body as a
// JSON object, empty when it was not one.
type OutboundAnswer struct {
	OK   bool
	Data map[string]any
}

// Get is a GET of u.
func (c OutboundCaller) Get(ctx context.Context, u string) (OutboundAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return OutboundAnswer{}, err
	}
	return c.Do(req)
}

// PostForm is a POST of form to u.
func (c OutboundCaller) PostForm(ctx context.Context, u string, form url.Values) (OutboundAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return OutboundAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.Do(req)
}

// Do sends req and reads its answer.
func (c OutboundCaller) Do(req *http.Request) (OutboundAnswer, error) {
	ctx, cancel := context.WithTimeout(req.Context(), wait)
	defer cancel()
	res, err := c.c.Do(req.WithContext(ctx))
	if err != nil {
		return OutboundAnswer{}, ErrNoAnswer
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, outboundMost+1))
	if err != nil || len(body) > outboundMost {
		return OutboundAnswer{}, ErrNoAnswer
	}
	a := OutboundAnswer{OK: res.StatusCode >= 200 && res.StatusCode < 300, Data: map[string]any{}}
	var data map[string]any
	if json.Unmarshal(body, &data) == nil && data != nil {
		a.Data = data
	}
	return a, nil
}
