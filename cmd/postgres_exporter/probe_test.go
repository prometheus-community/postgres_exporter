// Copyright The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func TestHandleProbeRequiresTarget(t *testing.T) {
	authHandler, err := config.NewHandler(prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}

	handler := handleProbe(
		promslog.NewNopLogger(),
		authHandler,
		config.NewConfigWithDefaults(),
	)
	request := httptest.NewRequest(http.MethodGet, "/probe", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if got, want := response.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status code = %d, want %d", got, want)
	}
}

// TestHandleProbeRedactsTargetPassword checks that the probe logs the parsed
// DSN and not the raw target. TestDSNStringRedacted in the config package
// covers the forms that a password can take in a DSN.
func TestHandleProbeRedactsTargetPassword(t *testing.T) {
	const password = "probe-target-secret"

	// The port is closed, so the probe fails and logs the failure.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	authHandler, err := config.NewHandler(prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	var logs bytes.Buffer
	handler := handleProbe(
		slog.New(slog.NewTextHandler(&logs, nil)),
		authHandler,
		config.NewConfigWithDefaults(),
	)
	target := "postgresql://probe_user:" + password + "@" + address + "/postgres"
	request := httptest.NewRequest(http.MethodGet, "/probe?target="+target, nil)

	handler.ServeHTTP(httptest.NewRecorder(), request)

	output := logs.String()
	if strings.Contains(output, password) {
		t.Fatalf("logs contain the target password:\n%s", output)
	}
	if want := "target=postgresql://probe_user:******@" + address; !strings.Contains(output, want) {
		t.Fatalf("logs do not contain %q:\n%s", want, output)
	}
}

// TestHandleProbeMalformedTargetOmitsPassword checks that the probe rejects a
// target that does not parse, and that neither the logs nor the response body
// hold the password of that target.
func TestHandleProbeMalformedTargetOmitsPassword(t *testing.T) {
	const password = "probe-target-secret"

	authHandler, err := config.NewHandler(prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	var logs bytes.Buffer
	handler := handleProbe(
		slog.New(slog.NewTextHandler(&logs, nil)),
		authHandler,
		config.NewConfigWithDefaults(),
	)
	// The port is not a number, so the target does not parse as a URL.
	target := "postgresql://probe_user:" + password + "@127.0.0.1:invalid/postgres"
	request := httptest.NewRequest(http.MethodGet, "/probe?target="+target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if got, want := response.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status code = %d, want %d", got, want)
	}
	if body := response.Body.String(); strings.Contains(body, password) {
		t.Fatalf("response body contains the target password:\n%s", body)
	}
	output := logs.String()
	if strings.Contains(output, password) {
		t.Fatalf("logs contain the target password:\n%s", output)
	}
	if want := "failed to configure target"; !strings.Contains(output, want) {
		t.Fatalf("logs do not contain %q:\n%s", want, output)
	}
}
