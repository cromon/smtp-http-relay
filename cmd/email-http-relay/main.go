package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	exOK          = 0
	exUnavailable = 69
	exTempFail    = 75
	defaultConfig = "/run/config/relay.json"
)

type config struct {
	Endpoint          string            `json:"endpoint"`
	AuthType          string            `json:"auth_type"`
	Username          string            `json:"username"`
	PasswordFile      string            `json:"password_file"`
	ContentType       string            `json:"content_type"`
	Headers           map[string]string `json:"headers"`
	Timeout           string            `json:"timeout"`
	MaxMessageBytes   int64             `json:"max_message_bytes"`
	AllowInsecureHTTP bool              `json:"allow_insecure_http"`
}

func main() {
	os.Exit(run())
}

func run() int {
	configPath := os.Getenv("EMAIL_HTTP_RELAY_CONFIG")
	if configPath == "" {
		configPath = defaultConfig
	}

	cfg, err := readConfig(configPath)
	if err != nil {
		return fail(exUnavailable, "configuration error: %v", err)
	}

	password := ""
	if cfg.AuthType != "none" {
		password, err = readPassword(cfg.PasswordFile)
		if err != nil {
			return fail(exUnavailable, "credential error: %v", err)
		}
	}

	message, err := io.ReadAll(io.LimitReader(os.Stdin, cfg.MaxMessageBytes+1))
	if err != nil {
		return fail(exTempFail, "could not read message: %v", err)
	}
	if int64(len(message)) > cfg.MaxMessageBytes {
		return fail(exUnavailable, "message exceeds configured limit of %d bytes", cfg.MaxMessageBytes)
	}

	request, err := http.NewRequest(http.MethodPost, cfg.Endpoint, bytes.NewReader(message))
	if err != nil {
		return fail(exUnavailable, "could not create ingress request: %v", err)
	}
	request.Header.Set("Content-Type", cfg.ContentType)
	request.Header.Set("User-Agent", "SMTP HTTP email relay (Go)")
	for name, value := range cfg.Headers {
		request.Header.Set(name, value)
	}
	switch cfg.AuthType {
	case "basic":
		request.SetBasicAuth(cfg.Username, password)
	case "bearer":
		request.Header.Set("Authorization", "Bearer "+password)
	}

	client := &http.Client{
		Timeout: cfg.requestTimeout(),
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	response, err := client.Do(request)
	if err != nil {
		return fail(exTempFail, "ingress request failed: %v", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))

	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		return exOK
	}

	// Retain messages after endpoint failures so Exim can retry delivery.
	return fail(exTempFail, "HTTP endpoint returned status %d", response.StatusCode)
}

func readConfig(path string) (config, error) {
	file, err := os.Open(path)
	if err != nil {
		return config{}, err
	}
	defer file.Close()

	var cfg config
	if err := json.NewDecoder(file).Decode(&cfg); err != nil {
		return config{}, err
	}

	endpoint, err := url.ParseRequestURI(cfg.Endpoint)
	if err != nil || endpoint.Host == "" {
		return config{}, errors.New("endpoint must be an absolute HTTP or HTTPS URL")
	}
	if endpoint.User != nil {
		return config{}, errors.New("endpoint must not contain embedded credentials")
	}
	if endpoint.Scheme != "https" {
		if endpoint.Scheme != "http" || !cfg.AllowInsecureHTTP || !isLoopbackHost(endpoint.Hostname()) {
			return config{}, errors.New("endpoint must use HTTPS (HTTP is only allowed for a loopback host in local development)")
		}
	}
	if cfg.PasswordFile == "" {
		if cfg.AuthType != "none" {
			return config{}, errors.New("password_file is required unless auth_type is none")
		}
	}
	if cfg.AuthType == "" {
		cfg.AuthType = "basic"
	}
	if cfg.AuthType != "basic" && cfg.AuthType != "bearer" && cfg.AuthType != "none" {
		return config{}, errors.New("auth_type must be basic, bearer, or none")
	}
	if cfg.AuthType == "basic" && cfg.Username == "" {
		cfg.Username = "actionmailbox"
	}
	if cfg.ContentType == "" {
		cfg.ContentType = "message/rfc822"
	}
	for name := range cfg.Headers {
		canonicalName := http.CanonicalHeaderKey(name)
		if canonicalName == "" || strings.EqualFold(name, "Host") || strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, "Transfer-Encoding") || strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Content-Type") {
			return config{}, fmt.Errorf("invalid or reserved header name %q", name)
		}
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = 25 * 1024 * 1024
	}
	if cfg.Timeout == "" {
		cfg.Timeout = "60s"
	}
	if _, err := time.ParseDuration(cfg.Timeout); err != nil {
		return config{}, fmt.Errorf("invalid timeout: %w", err)
	}

	return cfg, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (cfg config) requestTimeout() time.Duration {
	timeout, _ := time.ParseDuration(cfg.Timeout)
	return timeout
}

func readPassword(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	password := strings.TrimRight(string(content), "\r\n")
	if password == "" {
		return "", errors.New("password file is empty")
	}
	return password, nil
}

func fail(code int, format string, args ...any) int {
	_, _ = fmt.Fprintf(os.Stderr, "email-http-relay: "+format+"\n", args...)
	return code
}
