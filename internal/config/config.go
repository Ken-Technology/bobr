// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package config reads the server config from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
)

// Config is the server config.
type Config struct {
	DatabaseURL    string // BOBR_DATABASE_URL, required by `bobr serve`
	Listen         string // BOBR_LISTEN, default ":8080"
	MasterKey      []byte // BOBR_MASTER_KEY, base64 of 32 bytes; required by `bobr serve`
	BootstrapToken string // BOBR_BOOTSTRAP_TOKEN, optional
	LogLevel       string // BOBR_LOG_LEVEL, default "info"
	PublicURL      string // BOBR_PUBLIC_URL, optional, used for sign-in redirects
}

// Load reads the environment. It returns an error that names every missing or malformed variable at once.
func Load(getenv func(string) string) (Config, error) {
	var problems []string
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }

	c := Config{
		DatabaseURL:    get("BOBR_DATABASE_URL"),
		Listen:         get("BOBR_LISTEN"),
		BootstrapToken: get("BOBR_BOOTSTRAP_TOKEN"),
		LogLevel:       get("BOBR_LOG_LEVEL"),
		PublicURL:      get("BOBR_PUBLIC_URL"),
	}

	if c.DatabaseURL == "" {
		problems = append(problems, "BOBR_DATABASE_URL is required")
	}

	switch key := get("BOBR_MASTER_KEY"); {
	case key == "":
		problems = append(problems, "BOBR_MASTER_KEY is required")
	default:
		b, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(b) != 32 {
			problems = append(problems, "BOBR_MASTER_KEY must be the base64 of 32 bytes (try: openssl rand -base64 32)")
		}
		c.MasterKey = b
	}

	if c.Listen == "" {
		c.Listen = ":8080"
	}

	switch c.LogLevel {
	case "":
		c.LogLevel = "info"
	case "debug", "info", "warn", "error":
	default:
		problems = append(problems, "BOBR_LOG_LEVEL must be one of debug, info, warn, error")
	}

	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			problems = append(problems, "BOBR_PUBLIC_URL must be an http or https URL")
		}
	}

	if len(problems) > 0 {
		return Config{}, errors.New("config: " + strings.Join(problems, "; "))
	}
	return c, nil
}
