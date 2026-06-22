package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var appNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func main() {
	addr := flag.String("addr", ":8088", "HTTP listen address")
	dataDir := flag.String("data", "data", "directory for config files")
	flag.Parse()

	store := NewFileStore(*dataDir)
	server := NewServer(store)

	log.Printf("confer listening on http://127.0.0.1%s", displayAddr(*addr))
	log.Printf("config data directory: %s", store.Dir())

	if err := http.ListenAndServe(*addr, server); err != nil {
		log.Fatal(err)
	}
}

func displayAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return addr
	}
	return ""
}

// Server 提供最小配置中心 HTTP 服务。
type Server struct {
	store *FileStore
	mux   *http.ServeMux
}

// NewServer 创建配置中心 HTTP 服务。
func NewServer(store *FileStore) *Server {
	s := &Server{
		store: store,
		mux:   http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("GET /api/apps", s.handleListApps)
	s.mux.HandleFunc("GET /api/configs/{app}", s.handleGetConfigMeta)
	s.mux.HandleFunc("GET /configs/{app}", s.handleGetConfig)
	s.mux.HandleFunc("PUT /configs/{app}", s.handleSaveConfig)
	s.mux.HandleFunc("POST /configs/{app}", s.handleSaveConfig)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := indexTemplate.Execute(w, nil); err != nil {
		log.Printf("render index: %v", err)
	}
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (s *Server) handleGetConfigMeta(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	content, info, err := s.store.Get(app)
	if err != nil {
		writeErrorStatus(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app":       app,
		"content":   content,
		"updatedAt": info.ModTime().UTC().Format(time.RFC3339),
		"url":       "/configs/" + app,
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	content, info, err := s.store.Get(app)
	if err != nil {
		writeErrorStatus(w, err)
		return
	}

	w.Header().Set("Content-Type", contentTypeFor(app))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	_, _ = io.WriteString(w, content)
}

func (s *Server) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("read body: %w", err))
		return
	}
	content := strings.TrimRight(string(body), "\r\n") + "\n"

	info, err := s.store.Put(app, content)
	if err != nil {
		writeErrorStatus(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app":       app,
		"updatedAt": info.ModTime().UTC().Format(time.RFC3339),
		"url":       "/configs/" + app,
	})
}

func contentTypeFor(app string) string {
	switch strings.ToLower(filepath.Ext(app)) {
	case ".json":
		return "application/json; charset=utf-8"
	case ".toml":
		return "application/toml; charset=utf-8"
	case ".properties":
		return "text/plain; charset=utf-8"
	default:
		if typ := mime.TypeByExtension(filepath.Ext(app)); typ != "" {
			return typ
		}
		return "application/yaml; charset=utf-8"
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeErrorStatus(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidAppName):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

// ErrInvalidAppName 表示配置应用名不合法。
var ErrInvalidAppName = errors.New("invalid app name")

// FileStore 使用本地文件保存配置。
type FileStore struct {
	dir string
}

// NewFileStore 创建本地文件存储。
func NewFileStore(dir string) *FileStore {
	return &FileStore{dir: dir}
}

// Dir 返回存储目录。
func (s *FileStore) Dir() string {
	return s.dir
}

// List 返回已有配置应用列表。
func (s *FileStore) List() ([]string, error) {
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("read data directory: %w", err)
	}

	apps := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".properties") {
			apps = append(apps, name)
		}
	}
	sort.Strings(apps)
	return apps, nil
}

// Get 读取指定应用配置。
func (s *FileStore) Get(app string) (string, os.FileInfo, error) {
	path, err := s.path(app)
	if err != nil {
		return "", nil, err
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("read config %q: %w", app, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, fmt.Errorf("stat config %q: %w", app, err)
	}
	return string(content), info, nil
}

// Put 保存指定应用配置。
func (s *FileStore) Put(app string, content string) (os.FileInfo, error) {
	path, err := s.path(app)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	tmp, err := os.CreateTemp(s.dir, ".tmp-"+app+"-*")
	if err != nil {
		return nil, fmt.Errorf("create temp config %q: %w", app, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.WriteString(tmp, content); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("write temp config %q: %w", app, err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp config %q: %w", app, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return nil, fmt.Errorf("save config %q: %w", app, err)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat config %q: %w", app, err)
	}
	return info, nil
}

func (s *FileStore) path(app string) (string, error) {
	if !appNamePattern.MatchString(app) {
		return "", ErrInvalidAppName
	}
	if filepath.Ext(app) == "" {
		app += ".yaml"
	}
	return filepath.Join(s.dir, app), nil
}

var indexTemplate = template.Must(template.New("index").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Confer</title>
  <style>
    :root {
      color-scheme: dark;
      --bg: #121412;
      --panel: #1a1e1a;
      --panel-2: #20251f;
      --text: #eef3e8;
      --muted: #9fa99b;
      --line: #343b32;
      --accent: #c6f36b;
      --accent-2: #ffcf5a;
      --danger: #ff7f6e;
      --shadow: 0 18px 60px rgba(0, 0, 0, .34);
    }

    * { box-sizing: border-box; }
    html, body { height: 100%; }
    body {
      margin: 0;
      background:
        linear-gradient(90deg, rgba(198, 243, 107, .05) 1px, transparent 1px),
        linear-gradient(rgba(198, 243, 107, .04) 1px, transparent 1px),
        radial-gradient(circle at 20% 0%, rgba(198, 243, 107, .12), transparent 32rem),
        var(--bg);
      background-size: 38px 38px, 38px 38px, auto, auto;
      color: var(--text);
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
      letter-spacing: 0;
    }

    button, input, textarea { font: inherit; }

    .shell {
      display: grid;
      grid-template-columns: minmax(220px, 300px) minmax(0, 1fr);
      min-height: 100vh;
    }

    aside {
      border-right: 1px solid var(--line);
      background: rgba(18, 20, 18, .84);
      padding: 22px;
    }

    main {
      padding: 22px;
      min-width: 0;
    }

    .brand {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      margin-bottom: 24px;
    }

    .brand h1 {
      font-size: 22px;
      margin: 0;
      letter-spacing: 0;
    }

    .pulse {
      width: 11px;
      height: 11px;
      border-radius: 50%;
      background: var(--accent);
      box-shadow: 0 0 22px rgba(198, 243, 107, .9);
    }

    .new-app {
      display: grid;
      gap: 10px;
      margin-bottom: 22px;
    }

    input, textarea {
      width: 100%;
      color: var(--text);
      background: #0d0f0d;
      border: 1px solid var(--line);
      border-radius: 6px;
      outline: none;
    }

    input {
      height: 40px;
      padding: 0 12px;
    }

    input:focus, textarea:focus {
      border-color: rgba(198, 243, 107, .72);
      box-shadow: 0 0 0 3px rgba(198, 243, 107, .12);
    }

    button {
      height: 40px;
      border: 1px solid var(--line);
      border-radius: 6px;
      background: var(--panel-2);
      color: var(--text);
      cursor: pointer;
    }

    button:hover { border-color: rgba(198, 243, 107, .65); }
    button.primary {
      background: var(--accent);
      border-color: var(--accent);
      color: #11140c;
      font-weight: 700;
    }

    .list {
      display: grid;
      gap: 8px;
    }

    .app-item {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      width: 100%;
      text-align: left;
      padding: 0 12px;
    }

    .app-item.active {
      border-color: var(--accent);
      background: rgba(198, 243, 107, .09);
    }

    .editor {
      min-height: calc(100vh - 44px);
      display: grid;
      grid-template-rows: auto auto minmax(420px, 1fr) auto;
      background: rgba(26, 30, 26, .86);
      border: 1px solid var(--line);
      border-radius: 8px;
      box-shadow: var(--shadow);
      overflow: hidden;
    }

    .topbar {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 16px;
      padding: 16px 18px;
      border-bottom: 1px solid var(--line);
    }

    .title {
      min-width: 0;
    }

    .title h2 {
      margin: 0 0 6px;
      font-size: 18px;
      letter-spacing: 0;
      overflow-wrap: anywhere;
    }

    .url {
      color: var(--muted);
      font-size: 12px;
      overflow-wrap: anywhere;
    }

    .actions {
      display: flex;
      gap: 10px;
      flex-wrap: wrap;
      justify-content: flex-end;
    }

    .status {
      min-height: 34px;
      padding: 10px 18px;
      color: var(--muted);
      border-bottom: 1px solid var(--line);
      font-size: 13px;
    }

    .status.error { color: var(--danger); }
    .status.ok { color: var(--accent); }

    textarea {
      min-height: 420px;
      height: 100%;
      resize: none;
      border: 0;
      border-radius: 0;
      padding: 18px;
      line-height: 1.6;
      tab-size: 2;
    }

    .footer {
      display: flex;
      justify-content: space-between;
      gap: 12px;
      padding: 12px 18px;
      border-top: 1px solid var(--line);
      color: var(--muted);
      font-size: 12px;
    }

    .empty {
      display: grid;
      place-items: center;
      min-height: calc(100vh - 44px);
      color: var(--muted);
      border: 1px dashed var(--line);
      border-radius: 8px;
      text-align: center;
      padding: 30px;
    }

    @media (max-width: 820px) {
      .shell {
        grid-template-columns: 1fr;
      }
      aside {
        border-right: 0;
        border-bottom: 1px solid var(--line);
      }
      main { padding: 14px; }
      .topbar { align-items: flex-start; flex-direction: column; }
      .actions { justify-content: flex-start; }
    }
  </style>
</head>
<body>
  <div class="shell">
    <aside>
      <div class="brand">
        <h1>confer</h1>
        <span class="pulse" aria-hidden="true"></span>
      </div>
      <div class="new-app">
        <input id="appName" placeholder="order-service.yaml" autocomplete="off">
        <button id="createBtn" class="primary">New config</button>
      </div>
      <div id="appList" class="list"></div>
    </aside>

    <main>
      <section id="empty" class="empty">
        <div>
          <strong>No config selected</strong>
          <p>Create or choose an app config.</p>
        </div>
      </section>

      <section id="editor" class="editor" hidden>
        <div class="topbar">
          <div class="title">
            <h2 id="currentApp"></h2>
            <div id="currentUrl" class="url"></div>
          </div>
          <div class="actions">
            <button id="copyBtn">Copy URL</button>
            <button id="reloadBtn">Reload</button>
            <button id="saveBtn" class="primary">Save</button>
          </div>
        </div>
        <div id="status" class="status">Ready.</div>
        <textarea id="content" spellcheck="false"></textarea>
        <div class="footer">
          <span>GET /configs/{app}</span>
          <span>PUT /configs/{app}</span>
        </div>
      </section>
    </main>
  </div>

  <script>
    const state = { app: "", apps: [] };
    const appList = document.querySelector("#appList");
    const appName = document.querySelector("#appName");
    const editor = document.querySelector("#editor");
    const empty = document.querySelector("#empty");
    const currentApp = document.querySelector("#currentApp");
    const currentUrl = document.querySelector("#currentUrl");
    const content = document.querySelector("#content");
    const statusEl = document.querySelector("#status");

    const sample = app => {
      const name = app.replace(/\.(yaml|yml|json|properties)$/i, "");
      return "server:\n  port: 8080\napp:\n  name: " + name + "\n  debug: true\n";
    };

    function setStatus(text, kind = "") {
      statusEl.textContent = text;
      statusEl.className = "status " + kind;
    }

    function normalizeApp(name) {
      name = name.trim();
      if (!name) return "";
      if (!/\.(yaml|yml|json|properties)$/i.test(name)) name += ".yaml";
      return name;
    }

    async function refreshApps() {
      const res = await fetch("/api/apps");
      const data = await res.json();
      state.apps = data.apps || [];
      renderApps();
    }

    function renderApps() {
      appList.innerHTML = "";
      for (const app of state.apps) {
        const button = document.createElement("button");
        button.className = "app-item" + (app === state.app ? " active" : "");
        button.textContent = app;
        button.addEventListener("click", () => loadApp(app));
        appList.appendChild(button);
      }
    }

    async function loadApp(app) {
      state.app = app;
      renderApps();
      empty.hidden = true;
      editor.hidden = false;
      currentApp.textContent = app;
      currentUrl.textContent = location.origin + "/configs/" + app;
      setStatus("Loading...");

      const res = await fetch("/api/configs/" + encodeURIComponent(app));
      if (!res.ok) {
        setStatus(await readError(res), "error");
        return;
      }
      const data = await res.json();
      content.value = data.content || "";
      setStatus("Loaded " + app + " at " + new Date(data.updatedAt).toLocaleString(), "ok");
    }

    async function saveCurrent() {
      if (!state.app) return;
      setStatus("Saving...");
      const res = await fetch("/configs/" + encodeURIComponent(state.app), {
        method: "PUT",
        headers: { "Content-Type": "text/plain; charset=utf-8" },
        body: content.value
      });
      if (!res.ok) {
        setStatus(await readError(res), "error");
        return;
      }
      const data = await res.json();
      setStatus("Saved at " + new Date(data.updatedAt).toLocaleString(), "ok");
      await refreshApps();
    }

    async function createConfig() {
      const app = normalizeApp(appName.value);
      if (!app) {
        appName.focus();
        return;
      }
      state.app = app;
      empty.hidden = true;
      editor.hidden = false;
      currentApp.textContent = app;
      currentUrl.textContent = location.origin + "/configs/" + app;
      content.value = sample(app);
      appName.value = "";
      await saveCurrent();
      await loadApp(app);
    }

    async function readError(res) {
      try {
        const data = await res.json();
        return data.error || res.statusText;
      } catch {
        return res.statusText;
      }
    }

    document.querySelector("#createBtn").addEventListener("click", createConfig);
    document.querySelector("#saveBtn").addEventListener("click", saveCurrent);
    document.querySelector("#reloadBtn").addEventListener("click", () => loadApp(state.app));
    document.querySelector("#copyBtn").addEventListener("click", async () => {
      await navigator.clipboard.writeText(location.origin + "/configs/" + state.app);
      setStatus("Copied config URL.", "ok");
    });
    appName.addEventListener("keydown", event => {
      if (event.key === "Enter") createConfig();
    });

    refreshApps().catch(err => setStatus(err.message, "error"));
  </script>
</body>
</html>`))
