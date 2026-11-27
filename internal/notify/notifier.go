// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package notify delivers notifications to the channels of a project's settings
// (observability.channels): a webhook gets the whole notification as signed JSON, a Slack
// incoming webhook gets its title and text. It also holds the health job, which tells the
// project's health channel when this process's own counters show something wrong.
package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// The delivery limits: three tries, 1 and then 4 seconds apart, each with its own 10-second timeout.
const (
	tries      = 3
	tryTimeout = 10 * time.Second
)

// waits[i] is the wait before try i+2.
var waits = [tries - 1]time.Duration{time.Second, 4 * time.Second}

// metricNotify is the counter of notifications sent to each channel, by outcome.
const metricNotify = "bobr_notify_total"

// Outcomes of metricNotify.
const (
	outcomeSent   = "sent"
	outcomeFailed = "failed"
)

// ErrSettings is wrapped by the error of a Send that could not read the project's settings: the store
// failed, or the settings object does not decode. It is not the channel's failure, and its text can hold
// the store's own error, so the channel test route answers it as a store error.
var ErrSettings = errors.New("the settings cannot be read")

// Notifier sends notifications to the channels of a project's settings. It reads the settings and
// the channel's secrets on every send, so a channel set a moment ago works at once. Notify blocks
// while it delivers: call it from a job or a route, never on the call path. No error, log line or
// metric it makes holds a channel's URL or a secret.
type Notifier struct {
	st     core.Store
	box    core.SecretBox
	client *http.Client
	log    *slog.Logger
	// sleep waits d before the next try; it returns early, with an error, when ctx ends. Tests replace it.
	sleep func(ctx context.Context, d time.Duration) error

	mu     sync.Mutex
	counts map[countKey]float64
}

type countKey struct{ project, channel, outcome string }

var (
	_ core.Notifier      = (*Notifier)(nil)
	_ core.MetricsSource = (*Notifier)(nil)
)

// New returns a Notifier that reads channels from st, opens their secrets with box and posts with
// client: in wire.go, the shared outbound client.
func New(st core.Store, box core.SecretBox, client *http.Client, log *slog.Logger) *Notifier {
	return &Notifier{st: st, box: box, client: client, log: log, sleep: sleep, counts: map[countKey]float64{}}
}

// Notify is Send without the status.
func (c *Notifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	_, err := c.Send(ctx, project, channel, n)
	return err
}

// Send delivers n to the channel of project and returns the status a 2xx answer had. A channel the
// settings do not have, or one that is disabled, answers an error wrapping core.ErrNotFound and
// sends nothing; settings it cannot read answer an error wrapping ErrSettings. Any other failure is
// an error that wraps neither, with the last status the channel answered (0 when none came).
func (c *Notifier) Send(ctx context.Context, project, channel string, n core.Notification) (int, error) {
	obs, err := observability(ctx, c.st, project)
	if err != nil {
		return 0, fmt.Errorf("channel %s: %w", channel, err)
	}
	spec, ok := core.ChannelSpec{}, false
	if obs != nil {
		spec, ok = obs.Channels[channel]
	}
	if !ok {
		return 0, core.Errorf(core.ErrNotFound, "channel %s does not exist in the settings of project %s", channel, project)
	}
	if spec.Disabled {
		return 0, core.Errorf(core.ErrNotFound, "channel %s is disabled", channel)
	}
	status := 0
	p, err := c.prepare(ctx, project, channel, spec, n)
	if err == nil {
		status, err = c.deliver(ctx, channel, p)
	}
	if err != nil {
		c.count(project, channel, outcomeFailed)
		return status, err
	}
	c.count(project, channel, outcomeSent)
	return status, nil
}

// Metrics answers bobr_notify_total, one counter per project, channel and outcome.
func (c *Notifier) Metrics() []core.Metric {
	c.mu.Lock()
	out := make([]core.Metric, 0, len(c.counts))
	for k, v := range c.counts {
		out = append(out, core.Metric{Name: metricNotify, Help: "Notifications sent to each channel, by outcome", Type: "counter",
			Labels: map[string]string{"project": k.project, "channel": k.channel, "outcome": k.outcome}, Value: v})
	}
	c.mu.Unlock()
	slices.SortFunc(out, func(a, b core.Metric) int {
		return cmp.Or(cmp.Compare(a.Labels["project"], b.Labels["project"]), cmp.Compare(a.Labels["channel"], b.Labels["channel"]),
			cmp.Compare(a.Labels["outcome"], b.Labels["outcome"]))
	})
	return out
}

func (c *Notifier) count(project, channel, outcome string) {
	c.mu.Lock()
	c.counts[countKey{project, channel, outcome}]++
	c.mu.Unlock()
}

// post is one request a channel makes: where, what and with which headers.
type post struct {
	target string
	body   []byte
	header http.Header
}

// prepare builds the request of a channel: its URL, read from the spec or its secret and checked, and
// the body its type sends.
func (c *Notifier) prepare(ctx context.Context, project, channel string, spec core.ChannelSpec, n core.Notification) (post, error) {
	var target string
	if spec.URLRef != "" && (spec.Type == core.ChannelSlack || spec.URL == "") {
		u, err := c.secret(ctx, project, channel, spec.URLRef)
		if err != nil {
			return post{}, err
		}
		target = strings.TrimSpace(string(u))
	}
	var p post
	var err error
	switch spec.Type {
	case core.ChannelWebhook:
		if spec.URL != "" {
			target = spec.URL
		}
		var secret []byte
		if spec.SecretRef != "" {
			if secret, err = c.secret(ctx, project, channel, spec.SecretRef); err != nil {
				return post{}, err
			}
		}
		p, err = webhookPost(n, secret, spec.SecretRef != "")
	case core.ChannelSlack:
		p, err = slackPost(n)
	default:
		return post{}, fmt.Errorf("channel %s: type %q is not webhook or slack", channel, spec.Type)
	}
	if err != nil {
		return post{}, fmt.Errorf("channel %s: the notification cannot be encoded: %w", channel, err)
	}
	if !allowedURL(target) {
		return post{}, fmt.Errorf("channel %s: the URL is not an address bobr may call", channel)
	}
	p.target = target
	return p, nil
}

// secret opens the secret name of project. Its error names the channel and the secret, never the
// value, and does not wrap core.ErrNotFound: the channel exists, its config is wrong.
func (c *Notifier) secret(ctx context.Context, project, channel, name string) ([]byte, error) {
	sealed, err := c.st.GetSecret(ctx, project, name)
	if err == nil {
		var plain []byte
		if plain, err = c.box.Open(sealed, secretbox.SecretAAD(project, name)); err == nil {
			return plain, nil
		}
	}
	return nil, fmt.Errorf("channel %s: secret %s cannot be read", channel, name)
}

// deliver posts p up to three times: a network error, a 429 or a 5xx is tried again after the next
// wait, any other answer stops at once. It returns the last status the channel answered: a try that
// got no answer keeps the one before.
func (c *Notifier) deliver(ctx context.Context, channel string, p post) (int, error) {
	var status, made int
	var err error
	for made < tries {
		if made > 0 && c.sleep(ctx, waits[made-1]) != nil {
			break // ctx ended: report the tries made
		}
		var got int
		got, err = c.try(ctx, p)
		made++
		if got != 0 {
			status = got
		}
		if err == nil {
			return status, nil
		}
		if got != 0 && got != http.StatusTooManyRequests && got < 500 {
			return status, fmt.Errorf("channel %s: %w", channel, err)
		}
	}
	word := "tries"
	if made == 1 {
		word = "try"
	}
	return status, fmt.Errorf("channel %s: %w after %d %s", channel, err, made, word)
}

// try makes one POST with its own 10-second timeout. A 2xx answer is nil; any other answer is an
// error with its status; a network error has status 0 and is in fixed words (netError).
func (c *Notifier) try(ctx context.Context, p post) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.target, bytes.NewReader(p.body))
	if err != nil {
		return 0, errors.New("the URL is not valid")
	}
	req.Header = p.header.Clone()
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, netError(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, fmt.Errorf("answered HTTP %d", resp.StatusCode)
}

// netError is a client error in fixed words. A *url.Error prints the whole URL, and a dial, lookup or
// handshake error names the host and port, while a channel's URL can be a secret (url_ref).
func netError(err error) error {
	var dns *net.DNSError
	var timeout interface{ Timeout() bool }
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("canceled")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("timed out")
	case errors.As(err, &dns) && dns.IsNotFound:
		return errors.New("name not found")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("connection refused")
	case errors.As(err, &cert), errors.As(err, &record), errors.As(err, &op) && op.Op == "remote error": // the server's TLS alert
		return errors.New("TLS failed")
	}
	return errors.New("network error")
}

// sleep waits d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// allowedURL is the outbound URL check of the settings (core's validOutboundURL): http or https, a host,
// no user info, no "#", and a host that is not a literal address outbound.Allowed refuses (link-local,
// unspecified, cloud metadata). The client checks every address again when it dials.
func allowedURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Contains(s, "#") {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err != nil || outbound.Allowed(ip, false)
}

// observability reads the observability block of project's settings object fresh from st: nil when the
// project has no settings object or the object has no block.
func observability(ctx context.Context, st core.Store, project string) (*core.ObservabilitySettings, error) {
	obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: project %s: %w", ErrSettings, project, err)
	}
	if obj == nil || obj.Deleted {
		return nil, nil
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, fmt.Errorf("%w: project %s: the object does not decode: %w", ErrSettings, project, err)
	}
	return spec.Observability, nil
}
