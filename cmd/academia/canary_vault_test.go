package main

// Canary exercises and sources for the vault (milestone 2). See the comment
// at the top of canary_test.go.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"myacademia/internal/history"
)

// vp builds /api/<route>/<vault path>, escaping each segment.
func vp(route, p string) string {
	return "/api/" + route + "/" + escapePath(p)
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

type fileInfo struct {
	Path, Hash string
	Text       *string
}

func (h *harness) fileHash(p string) string {
	h.t.Helper()
	_, data := h.expect(request{method: "GET", path: vp("files", p), session: true}, 200)
	var f fileInfo
	json.Unmarshal(data, &f)
	if f.Hash == "" {
		h.t.Fatalf("no hash for %s: %s", p, data)
	}
	return f.Hash
}

func (h *harness) put(p, content, base string, key string, status int) fileInfo {
	h.t.Helper()
	_, data := h.expect(request{method: "PUT", path: vp("files", p), session: key == "", key: key,
		body: map[string]string{"content": content, "baseHash": base}}, status)
	var f fileInfo
	json.Unmarshal(data, &f)
	return f
}

const (
	notePath = "Fall 2026/CS451/Notes on graphs.md"
	noteV1   = "# Graphs\n\nBreadth-first search expands the frontier one hop per round.\n"
	noteV2   = noteV1 + "\nPageRank uses a damping factor of 0.85. See {link}`Q&A`.\n"
)

func exerciseVaultFiles(h *harness) {
	pw := h.password
	h.agent = h.createKey("canary agent", false).token
	h.reader = h.createKey("canary reader", true).token

	f := h.put(notePath, noteV1, "", "", 201)
	h.put("Fall 2026/CS451/Q&A.md", "# Q&A\n\nQ. What is the frontier?\nA. The nodes found last round.\n", "", h.agent, 201)
	h.put("Fall 2026/CS451/Cheat sheet.html", "<!doctype html><title>x</title><script>fetch('/api/keys')</script><p>MapReduce</p>", "", "", 201)
	h.put("Fall 2026/CS451/diagram.svg", `<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>`, "", "", 201)

	h.expect(request{method: "GET", path: vp("files", notePath), session: true}, 200)
	h.expect(request{method: "GET", path: vp("files", notePath), key: h.agent}, 200)
	h.expect(request{method: "GET", path: "/api/files/", session: true}, 200)
	h.expect(request{method: "GET", path: vp("files", "Fall 2026"), session: true}, 200)
	h.expect(request{method: "GET", path: "/api/tree", session: true}, 200)
	h.expect(request{method: "GET", path: vp("raw", notePath), session: true}, 200)
	h.expect(request{method: "HEAD", path: vp("raw", notePath), key: h.agent}, 200)
	h.expect(request{method: "GET", path: vp("raw", notePath), session: true, header: map[string]string{"Range": "bytes=0-9"}}, 206)
	for _, p := range []string{"Fall 2026/CS451/Cheat sheet.html", "Fall 2026/CS451/diagram.svg"} {
		resp, _ := h.expect(request{method: "GET", path: vp("raw", p), session: true}, 200)
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox;") {
			h.t.Fatalf("%s served without the sandbox: %q", p, csp)
		}
	}

	demo := vp("demo", "Fall 2026/CS451/Cheat sheet.html")
	resp, _ := h.expect(request{method: "GET", path: demo + "?theme=" + url.QueryEscape(h.password), session: true}, 200)
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox allow-scripts; default-src 'none';") {
		h.t.Fatalf("a demo served without its seal: %q", csp)
	}
	h.expect(request{method: "GET", path: demo, session: true, header: map[string]string{"Sec-Fetch-Dest": "document"}}, 403)
	h.expect(request{method: "GET", path: demo, key: h.agent}, 403)

	// The canary as a stale base hash, in a body and in a query string.
	h.expect(request{method: "PUT", path: vp("files", notePath), session: true, body: map[string]string{"content": "x", "baseHash": pw}}, 409)
	h.expect(request{method: "PUT", path: vp("files", notePath), session: true, body: map[string]string{"content": "x"}}, 409)
	h.expect(request{method: "DELETE", path: vp("files", notePath) + "?baseHash=" + url.QueryEscape(pw), session: true}, 409)
	h.expect(request{method: "POST", path: "/api/move", session: true, body: map[string]string{"from": notePath, "to": "Fall 2026/x.md", "baseHash": pw}}, 409)
	f = h.put(notePath, noteV2, f.Hash, "", 200)

	// Folders, move, delete to the trash and back, delete for good.
	h.expect(request{method: "POST", path: vp("folders", "Fall 2026/CS451/Slides"), session: true}, 201)
	h.expect(request{method: "POST", path: vp("folders", "Fall 2026/CS451/Slides"), key: h.agent}, 409)
	h.expect(request{method: "POST", path: vp("folders", "Fall 2026/CS451/Scratch"), key: h.agent}, 201)
	scratch := h.put("Fall 2026/CS451/Scratch/draft.md", "draft", "", h.agent, 201)
	h.expect(request{method: "POST", path: "/api/move", key: h.agent,
		body: map[string]string{"from": "Fall 2026/CS451/Scratch/draft.md", "to": "Fall 2026/CS451/Scratch/draft 2.md", "baseHash": scratch.Hash}}, 200)
	h.expect(request{method: "DELETE", path: vp("files", "Fall 2026/CS451/Scratch/draft 2.md") + "?baseHash=" + scratch.Hash, key: h.agent}, 200)
	h.expect(request{method: "GET", path: vp("files", ".trash/Fall 2026/CS451/Scratch"), session: true}, 200)
	h.expect(request{method: "POST", path: "/api/move", session: true,
		body: map[string]string{"from": ".trash/Fall 2026/CS451/Scratch/draft 2.md", "to": "Fall 2026/CS451/Scratch/draft.md", "baseHash": scratch.Hash}}, 200)
	h.expect(request{method: "DELETE", path: vp("files", "Fall 2026/CS451/Scratch"), session: true}, 200)
	h.expect(request{method: "DELETE", path: vp("files", ".trash/Fall 2026/CS451/Scratch"), session: true}, 200)
	h.expect(request{method: "GET", path: vp("files", ".trash/Fall 2026/CS451/Scratch"), session: true}, 404)

	// Paths that try to leave the vault or reach .jj.
	for _, bad := range []string{"..%2F..%2Fstate%2Facademia.db", ".jj/repo/op_store", "%2Fetc%2Fpasswd", "a%00b"} {
		h.expect(request{method: "GET", path: "/api/files/" + bad, session: true}, 400)
	}
	h.expect(request{method: "PUT", path: "/api/files/.jj/x", session: true, body: map[string]string{"content": "x"}}, 400)
}

func exerciseLeases(h *harness) {
	base := h.fileHash(notePath)
	h.expect(request{method: "PUT", path: vp("leases", notePath), session: true}, 200)
	h.expect(request{method: "PUT", path: vp("files", notePath), key: h.agent, body: map[string]string{"content": "x", "baseHash": base}}, 423)
	h.expect(request{method: "PUT", path: vp("leases", notePath), key: h.agent}, 423)
	h.expect(request{method: "DELETE", path: vp("leases", notePath), key: h.agent}, 423)
	h.expect(request{method: "PUT", path: vp("leases", notePath), session: true}, 200) // renew
	base = h.put(notePath, noteV1, base, "", 200).Hash
	h.expect(request{method: "DELETE", path: vp("leases", notePath), session: true}, 204)
	h.put(notePath, noteV2, base, h.agent, 200)
}

// multipart builds an upload body.
func multipartUpload(fields map[string]string, files map[string][]byte) (string, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for name, data := range files {
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(data)
	}
	mw.Close()
	return mw.FormDataContentType(), b.String()
}

func (h *harness) upload(folder string, fields map[string]string, files map[string][]byte, status int) []byte {
	h.t.Helper()
	ct, body := multipartUpload(fields, files)
	_, data := h.expect(request{method: "POST", path: vp("upload", folder), key: h.agent, raw: body,
		header: map[string]string{"Content-Type": ct}}, status)
	return data
}

func exerciseUploads(h *harness) {
	slides := "Fall 2026/CS451/Slides"
	pdf := []byte("%PDF-1.4\n% made-up slide deck for the canary test\n%%EOF\n")
	png := []byte("\x89PNG\r\n\x1a\nmade-up image")
	data := h.upload(slides, nil, map[string][]byte{"05 - Graphs.pdf": pdf, "frontier.png": png}, 200)
	var out struct {
		Files []struct{ Name, Path, Hash string }
	}
	json.Unmarshal(data, &out)
	if len(out.Files) != 2 {
		h.t.Fatalf("upload: %s", data)
	}
	hashes := map[string]string{}
	for _, f := range out.Files {
		hashes[filepath.Base(f.Path)] = f.Hash
	}
	// Replacing needs the base hash. The canary as one is refused unechoed.
	h.upload(slides, nil, map[string][]byte{"05 - Graphs.pdf": append(pdf, '\n')}, 409)
	bad, _ := json.Marshal(map[string]string{"05 - Graphs.pdf": h.password})
	h.upload(slides, map[string]string{"baseHashes": string(bad)}, map[string][]byte{"05 - Graphs.pdf": append(pdf, '\n')}, 409)
	good, _ := json.Marshal(map[string]string{"05 - Graphs.pdf": hashes["05 - Graphs.pdf"]})
	h.upload(slides, map[string]string{"baseHashes": string(good)}, map[string][]byte{"05 - Graphs.pdf": append(pdf, '\n')}, 200)
	// Over the limit (-max-upload-mb 2).
	h.upload(slides, nil, map[string][]byte{"huge.pdf": bytes.Repeat([]byte("x"), 2<<20+1)}, 413)
}

// keepZip records every entry of a downloaded zip as an artifact.
func (h *harness) keepZip(where string, data []byte) {
	h.t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		h.t.Fatalf("%s is not a zip: %v", where, err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, ".jj") {
			h.t.Errorf("%s holds %s", where, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			h.t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			h.t.Fatal(err)
		}
		h.unzipped = append(h.unzipped, artifact{where: where + ": " + f.Name, data: b})
		h.unzipped = append(h.unzipped, artifact{where: where + ": name of " + f.Name, data: []byte(f.Name + "\n" + f.Comment)})
	}
}

func exerciseDownloads(h *harness) {
	h.expect(request{method: "GET", path: vp("download", notePath), key: h.agent}, 200)
	h.expect(request{method: "GET", path: vp("download", "Fall 2026/CS451/Slides/05 - Graphs.pdf"), session: true}, 200)
	_, folder := h.expect(request{method: "GET", path: vp("download", "Fall 2026/CS451"), session: true}, 200)
	h.keepZip("folder zip", folder)
	_, backup := h.expect(request{method: "GET", path: "/api/backup", key: h.reader}, 200)
	h.keepZip("backup zip", backup)
	if !bytes.Contains(backup, []byte("vault/Fall 2026/CS451/Notes on graphs.md")) {
		h.t.Fatal("backup is missing the note")
	}
}

func exerciseSearch(h *harness) {
	pw := h.password
	for _, q := range []string{"frontier", "damping factor", "graphs pdf"} {
		h.expect(request{method: "GET", path: "/api/search?q=" + url.QueryEscape(q), session: true}, 200)
	}
	h.expect(request{method: "GET", path: "/api/search?kind=name&q=notes", key: h.agent}, 200)
	// The canary as a search query and in headers: answered, recorded nowhere.
	_, data := h.expect(request{method: "GET", path: "/api/search?q=" + url.QueryEscape(pw), session: true,
		header: map[string]string{"User-Agent": pw, "X-Search-Context": pw, "Referer": "https://example.com/?q=" + url.QueryEscape(pw)}}, 200)
	if !bytes.Contains(data, []byte(`"results":[]`)) {
		h.t.Fatalf("search for the canary found something: %s", data)
	}
	h.expect(request{method: "GET", path: "/api/search?kind=name&q=" + url.QueryEscape(pw), key: h.agent}, 200)
	h.expect(request{method: "GET", path: "/api/search?q=x&kind=" + url.QueryEscape(pw), session: true}, 400)
	_, links := h.expect(request{method: "GET", path: vp("links", "Fall 2026/CS451/Q&A.md"), session: true}, 200)
	if !bytes.Contains(links, []byte("Notes on graphs.md")) {
		h.t.Fatalf("backlinks: %s", links)
	}
}

type versionsResp struct {
	Versions []struct {
		ID, Title string
		Changes   []history.Change
	}
}

func (h *harness) versions(p string) versionsResp {
	h.t.Helper()
	_, data := h.expect(request{method: "GET", path: vp("history", p), session: true}, 200)
	var v versionsResp
	json.Unmarshal(data, &v)
	return v
}

// waitVersions waits for a file to have at least n committed versions.
func (h *harness) waitVersions(p string, n int) versionsResp {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		v := h.versions(p)
		if len(v.Versions) >= n {
			return v
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s has %d versions, want %d", p, len(v.Versions), n)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func exerciseHistory(h *harness) {
	pw := h.password
	h.expect(request{method: "POST", path: "/api/checkpoint", session: true, body: map[string]string{"message": "Canary checkpoint before history"}}, 200)
	h.expect(request{method: "POST", path: "/api/checkpoint", key: h.agent, body: map[string]string{"message": ""}}, 400)

	// The push after the checkpoint fails, and says why.
	deadline := time.Now().Add(20 * time.Second)
	for {
		var repo struct{ URL, Problem string }
		_, body := h.expect(request{method: "GET", path: "/api/repo", key: h.reader}, 200)
		json.Unmarshal(body, &repo)
		if repo.URL != "ssh://git@127.0.0.1:1/canary/vault.git" {
			h.t.Fatalf("repo %+v", repo)
		}
		if strings.Contains(repo.Problem, "refused") {
			break
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("no push was tried: %+v", repo)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A change committed by the timer.
	timed := "Fall 2026/CS451/Timed.md"
	h.put(timed, "first\n", "", h.agent, 201)
	v := h.waitVersions(timed, 1)
	if v.Versions[0].Title != "" || !slices.Contains(v.Versions[0].Changes, history.Change{Actor: "key:canary agent", Did: "created"}) {
		h.t.Fatalf("timed commit: %+v", v.Versions[0])
	}
	h.put(timed, "first\nsecond\n", h.fileHash(timed), "", 200)
	v = h.waitVersions(timed, 2)
	older := v.Versions[1].ID

	h.expect(request{method: "GET", path: "/api/versions/" + older + "/" + escapePath(timed), session: true}, 200)
	h.expect(request{method: "GET", path: "/api/versions/" + older + "/" + escapePath(timed) + "?download=1", key: h.reader}, 200)
	h.expect(request{method: "POST", path: vp("restore", timed), key: h.agent,
		body: map[string]string{"version": older, "baseHash": h.fileHash(timed)}}, 200)

	// Bad version ids are refused. (The request log records paths by
	// design, so the canary goes only into queries and bodies here.)
	h.expect(request{method: "GET", path: "/api/versions/not-a-commit-id/x.md", session: true}, 400)
	h.expect(request{method: "GET", path: "/api/versions/" + strings.Repeat("e", 40) + "/" + escapePath(timed), session: true}, 404)
	// The canary as a version id, in a body.
	h.expect(request{method: "POST", path: vp("restore", timed), session: true, body: map[string]string{"version": pw}}, 400)
	h.expect(request{method: "POST", path: vp("restore", timed), session: true, body: map[string]string{"version": older, "baseHash": pw}}, 409)
	h.expect(request{method: "POST", path: "/api/checkpoint", session: true, body: map[string]string{"message": "Canary checkpoint after restore"}}, 200)
}

func exerciseReadOnlyVault(h *harness) {
	r := h.reader
	for _, p := range []string{vp("files", notePath), "/api/tree", vp("raw", notePath), vp("history", notePath),
		vp("links", notePath), "/api/search?q=graphs"} {
		h.expect(request{method: "GET", path: p, key: r}, 200)
	}
	base := h.fileHash(notePath)
	for _, rq := range []request{
		{method: "PUT", path: vp("files", notePath), body: map[string]string{"content": "x", "baseHash": base}},
		{method: "DELETE", path: vp("files", notePath) + "?baseHash=" + base},
		{method: "POST", path: vp("folders", "x")},
		{method: "POST", path: "/api/move", body: map[string]string{"from": notePath, "to": "x.md", "baseHash": base}},
		{method: "PUT", path: vp("leases", notePath)},
		{method: "POST", path: "/api/checkpoint", body: map[string]string{"message": "x"}},
	} {
		rq.key = r
		h.expect(rq, 403)
	}
}

// collectHistory reads the vault's whole jj history through jj itself (the
// store is compressed, so a raw scan of .jj would miss it): every commit
// with its message, the operation log, and every version of every file.
func collectHistory(h *harness) []artifact {
	h.t.Helper()
	vault := filepath.Join(h.dataDir, "vault")
	jj := func(args ...string) []byte {
		h.t.Helper()
		full := append([]string{"-R", vault, "--ignore-working-copy", "--config", "ui.color=never", "--config", "ui.paginate=never"}, args...)
		cmd := exec.Command("jj", full...)
		cmd.Dir = vault
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin:" + jjBinDir(), "JJ_CONFIG=", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		out, err := cmd.Output()
		if err != nil {
			h.t.Fatalf("jj %v: %v", args[0], err)
		}
		return out
	}
	arts := []artifact{
		{where: "commits", data: jj("log", "--no-graph", "-r", "all()", "-T", `json(self) ++ "\n"`)},
		{where: "operation log", data: jj("op", "log", "--no-graph", "-T", `json(self) ++ "\n"`)},
	}
	ids := strings.Fields(string(jj("log", "--no-graph", "-r", "all()", "-T", `commit_id ++ "\n"`)))
	files := 0
	for _, id := range ids {
		rev := "commit_id(" + id + ")"
		for _, p := range strings.Split(strings.TrimSpace(string(jj("file", "list", "-r", rev))), "\n") {
			if p == "" {
				continue
			}
			fs := `root-file:"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
			arts = append(arts, artifact{where: fmt.Sprintf("%s in %s", p, id[:12]), data: jj("file", "show", "-r", rev, "--", fs)})
			files++
		}
		arts = append(arts, artifact{where: "diff of " + id[:12], data: jj("diff", "--git", "-r", rev)})
	}
	if len(ids) < 4 || files == 0 {
		h.t.Fatalf("expected a real history to scan: %d commits, %d file versions", len(ids), files)
	}
	if !bytes.Contains(arts[0].data, []byte("Canary checkpoint before history")) {
		h.t.Fatal("the checkpoint is not in the history")
	}
	return arts
}

// jjBinDir is the directory of the jj on PATH, so the collector uses the
// server's binary.
func jjBinDir() string {
	p, err := exec.LookPath("jj")
	if err != nil {
		return ""
	}
	return filepath.Dir(p)
}
