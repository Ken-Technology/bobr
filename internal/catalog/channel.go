// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The channel commands set where notifications go: the channels of the project's settings object
// (observability.channels). Each write is a merge patch of that object, so the other settings stay.

var channelNameArg = Arg{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "channel name, like ops"}

func init() {
	register(Command{
		Path: []string{"channel", "set"},
		Summary: "Send notifications to a webhook, as signed JSON, or to a Slack incoming webhook; " +
			"set replaces the channel's address and secrets, so a flag left out is removed from it",
		Args: []Arg{channelNameArg,
			{Name: "type", Kind: ArgString, Required: true, Help: "webhook or slack"},
			{Name: "url", Kind: ArgString, Help: "webhook only: where to post, like https://hooks.example.com/bobr"},
			{Name: "url-secret", Kind: ArgString, Help: "a secret holding the URL; a slack channel's URL always goes here"},
			{Name: "secret", Kind: ArgString, Help: "webhook only: a secret that signs each post (X-Bobr-Signature)"},
		},
		Write:       true,
		NeedsReason: true,
		Build:       buildChannelSet,
		Print:       printWrite,
	})
	register(Command{
		Path:    []string{"channel", "list"},
		Summary: "List the notification channels and where health notifications go",
		Build: func(v Values) (Request, error) {
			return getObject(core.KindSettings, settingsName), nil
		},
		Print: printChannels,
		ToolAnswer: func(body []byte) ([]byte, error) {
			list, err := channelRows(body)
			if err != nil {
				return nil, err
			}
			return json.Marshal(list)
		},
	})
	register(Command{
		Path:    []string{"channel", "test"},
		Summary: "Send one test notification to a channel and show what it answered",
		Args:    []Arg{channelNameArg},
		// It posts to the channel's webhook, so its MCP tool is not read-only.
		Mutates: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/channels/" + url.PathEscape(v.String("name")) + "/test"}, nil
		},
		Print: printChannelTest,
	})
	register(Command{
		Path:        []string{"channel", "delete"},
		Summary:     "Remove a channel; refused while an alert sends to it",
		Args:        []Arg{channelNameArg},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			return observabilityPatch(map[string]any{"channels": map[string]any{v.String("name"): nil}}), nil
		},
		Print: printWrite,
	})
}

// buildChannelSet checks the flags and sends the channel's type, address and secrets: a flag left out sends
// null, so the merge patch removes an old value. disabled stays as it is.
func buildChannelSet(v Values) (Request, error) {
	switch v.String("type") {
	case core.ChannelWebhook:
		if !v.Has("url") && !v.Has("url-secret") {
			return Request{}, errors.New("a webhook needs --url or --url-secret")
		}
	case core.ChannelSlack:
		if v.Has("url") || !v.Has("url-secret") {
			return Request{}, errors.New("a slack channel takes its URL from a secret: use --url-secret")
		}
	default:
		return Request{}, errors.New("--type must be webhook or slack")
	}
	str := func(flag string) any {
		if v.Has(flag) {
			return v.String(flag)
		}
		return nil
	}
	spec := map[string]any{
		"type":       v.String("type"),
		"url":        str("url"),
		"url_ref":    str("url-secret"),
		"secret_ref": str("secret"),
	}
	return observabilityPatch(map[string]any{"channels": map[string]any{v.String("name"): spec}}), nil
}

// printChannels prints one line per channel of the settings object, by name, then where health
// notifications go.
func printChannels(w io.Writer, body []byte) error {
	list, err := channelRows(body)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPE\tSENDS TO\tSIGNED BY\tSTATE")
	for _, c := range list.Channels {
		to, signed, state := c.URL, c.SecretRef, "on"
		if to == "" && c.URLRef != "" {
			to = "secret " + c.URLRef
		}
		if to == "" {
			to = "-"
		}
		if signed == "" {
			signed = "-"
		}
		if c.Disabled {
			state = "off"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", c.Name, c.Type, to, signed, state)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if list.HealthChannel != "" {
		_, err := fmt.Fprintf(w, "health notifications go to %s\n", list.HealthChannel)
		return err
	}
	_, err = fmt.Fprintln(w, "health notifications: not set")
	return err
}

// channelList is the channels as bobr channel list prints them and the channel_list tool answers them.
type channelList struct {
	Channels      []channelRow `json:"channels"`                 // by name, never null
	HealthChannel string       `json:"health_channel,omitempty"` // where health notifications go
}

// channelRow is one channel: its name and its settings.
type channelRow struct {
	Name string `json:"name"`
	core.ChannelSpec
}

// channelRows reads the channels of the settings object, sorted by name, and its health channel.
func channelRows(body []byte) (channelList, error) {
	spec, err := settingsSpec(body)
	if err != nil {
		return channelList{}, err
	}
	list := channelList{Channels: []channelRow{}}
	if obs := spec.Observability; obs != nil {
		for _, name := range slices.Sorted(maps.Keys(obs.Channels)) {
			list.Channels = append(list.Channels, channelRow{Name: name, ChannelSpec: obs.Channels[name]})
		}
		list.HealthChannel = obs.HealthChannel
	}
	return list, nil
}

// printChannelTest prints "sent to <name>: HTTP <status>".
func printChannelTest(w io.Writer, body []byte) error {
	var ans struct {
		Channel string `json:"channel"`
		Status  int    `json:"status"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "sent to %s: HTTP %d\n", ans.Channel, ans.Status)
	return err
}
