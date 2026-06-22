package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileStorePutGetList(t *testing.T) {
	store := NewFileStore(t.TempDir())

	if _, err := store.Put("order-service.yaml", "server:\n  port: 8080\n"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	content, _, err := store.Get("order-service.yaml")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if content != "server:\n  port: 8080\n" {
		t.Fatalf("content = %q, want saved yaml", content)
	}

	apps, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(apps) != 1 || apps[0] != "order-service.yaml" {
		t.Fatalf("apps = %#v, want order-service.yaml", apps)
	}
}

func TestFileStoreRejectsInvalidAppName(t *testing.T) {
	store := NewFileStore(t.TempDir())

	if _, err := store.Put("../secret.yaml", "x: y\n"); err == nil {
		t.Fatal("Put() error = nil, want invalid app error")
	}
}

func TestServerSaveAndReadConfig(t *testing.T) {
	server := httptest.NewServer(NewServer(NewFileStore(t.TempDir())))
	defer server.Close()

	req, err := http.NewRequest(http.MethodPut, server.URL+"/configs/order-service.yaml", strings.NewReader("app:\n  debug: true\n"))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT error = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200", resp.StatusCode)
	}

	resp, err = http.Get(server.URL + "/configs/order-service.yaml")
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", resp.StatusCode)
	}
	if string(body) != "app:\n  debug: true\n" {
		t.Fatalf("body = %q, want saved content", string(body))
	}
}

func TestServerReturnsNotFoundForMissingConfig(t *testing.T) {
	server := httptest.NewServer(NewServer(NewFileStore(t.TempDir())))
	defer server.Close()

	resp, err := http.Get(server.URL + "/configs/missing.yaml")
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}
