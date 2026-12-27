package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Models reached through an API have no hands of their own. Brainline gives
// them these tools, limited to the work folder and to the agent's permissions.
type tool struct {
	Name, Desc string
	Params     map[string]string // name to description, all required strings
	Order      []string
}

func toolsFor(j Job) []tool {
	t := []tool{
		{"list_files", "List the files under a folder. Use \".\" for the whole work folder.", map[string]string{"path": "folder"}, []string{"path"}},
		{"read_file", "Read a text file.", map[string]string{"path": "file"}, []string{"path"}},
	}
	if j.Agent.Edit != "deny" {
		t = append(t,
			tool{"write_file", "Create a file or replace all of its content.", map[string]string{"path": "file", "content": "the full new content"}, []string{"path", "content"}},
			tool{"replace_in_file", "Replace one exact piece of text in a file. It must appear exactly once.", map[string]string{"path": "file", "old": "exact text now", "new": "text to put there"}, []string{"path", "old", "new"}})
	}
	if j.Agent.Run != "deny" {
		t = append(t, tool{"run_command", "Run a shell command in the work folder and read its output.", map[string]string{"command": "command"}, []string{"command"}})
	}
	if j.Agent.Net != "deny" {
		t = append(t, tool{"open_web_page", "Read a public web page as text.", map[string]string{"url": "address"}, []string{"url"}})
	}
	return t
}

func (t tool) schema() map[string]any {
	props := map[string]any{}
	for k, d := range t.Params {
		props[k] = map[string]any{"type": "string", "description": d}
	}
	return props
}

const maxResult = 30000

// use runs one tool call. Mistakes are returned to the model as text; the
// error is only for reasons to stop the whole job.
func use(ctx context.Context, j Job, name, raw string) (string, bool, error) {
	var in map[string]string
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "The arguments were not valid: every value must be text.", true, nil
	}
	known := false
	for _, t := range toolsFor(j) {
		if t.Name == name {
			known = true
			for _, k := range t.Order {
				if _, ok := in[k]; !ok {
					return "Missing argument: " + k, true, nil
				}
			}
		}
	}
	if !known {
		return "There is no tool called " + name, true, nil
	}
	perm, verb, detail := "allow", "", in["path"]
	switch name {
	case "list_files":
		verb = "Listed files in "
	case "read_file":
		verb = "Read "
	case "write_file":
		perm, verb = j.Agent.Edit, "Wrote "
	case "replace_in_file":
		perm, verb = j.Agent.Edit, "Edited "
	case "run_command":
		perm, verb, detail = j.Agent.Run, "Ran ", in["command"]
	case "open_web_page":
		perm, verb, detail = j.Agent.Net, "Opened ", in["url"]
	}
	if perm != "allow" {
		q := map[string]string{"write_file": "change a file", "replace_in_file": "change a file", "run_command": "run a command", "open_web_page": "open a web page"}[name]
		ok, err := j.Ask(ctx, q, detail)
		if err != nil {
			return "", true, err
		}
		if !ok {
			return "The person did not allow this. Find another way or say what is blocked.", true, nil
		}
	}
	j.Emit(Event{Kind: "action", Text: verb + detail})
	out, err := do(ctx, j, name, in)
	if ctx.Err() != nil {
		return "", true, context.Cause(ctx)
	}
	if err != nil {
		return clip(out+"\nError: "+err.Error(), maxResult), true, nil
	}
	if out == "" {
		out = "Done, no output."
	}
	return clip(out, maxResult), false, nil
}

func do(ctx context.Context, j Job, name string, in map[string]string) (string, error) {
	switch name {
	case "run_command":
		c, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return Shell(c, j.Dir, in["command"], j.Emit)
	case "open_web_page":
		return openPage(ctx, in["url"])
	}
	// os.Root refuses every path that leaves the work folder, links included.
	root, err := os.OpenRoot(j.Dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	p := filepath.ToSlash(in["path"])
	if filepath.IsAbs(in["path"]) {
		p = filepath.ToSlash(rel(j.Dir, in["path"]))
	}
	p = path.Clean(p)
	for _, part := range strings.Split(strings.ToLower(p), "/") {
		if part == ".git" {
			return "", errors.New("the .git folder is off limits")
		}
	}
	switch name {
	case "list_files":
		var b strings.Builder
		n := 0
		err := fs.WalkDir(root.FS(), p, func(f string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && f != p && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".brainline") {
				return fs.SkipDir
			}
			if d.Name() == ".git" || d.IsDir() {
				return nil
			}
			if n++; n > 1000 {
				b.WriteString("and more\n")
				return fs.SkipAll
			}
			b.WriteString(f + "\n")
			return nil
		})
		return b.String(), err
	case "read_file":
		f, err := root.Open(p)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxResult*4))
		return string(b), err
	case "write_file":
		return "", write(root, p, in["content"])
	case "replace_in_file":
		b, err := root.ReadFile(p)
		if err != nil {
			return "", err
		}
		if n := strings.Count(string(b), in["old"]); n != 1 || in["old"] == "" {
			return "", fmt.Errorf("the old text appears %d times; it must appear once", n)
		}
		return "", write(root, p, strings.Replace(string(b), in["old"], in["new"], 1))
	}
	return "", errors.New("unknown tool")
}

func write(root *os.Root, p, content string) error {
	if d := path.Dir(p); d != "." {
		if err := root.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	mode := os.FileMode(0o644)
	if i, err := root.Stat(p); err == nil {
		mode = i.Mode().Perm()
	}
	return root.WriteFile(p, []byte(content), mode)
}

// webClient only connects to public addresses, so a page can't point an agent
// at your router or at programs on your computer.
var webClient = &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{Timeout: 10 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		return publicOnly(addr)
	}}).DialContext,
}}

func publicOnly(addr string) error {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		if proxy, _ := http.ProxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}}); proxy != nil {
			return nil // the connection is to your own proxy
		}
		return errors.New("that address isn't public")
	}
	return nil
}

var (
	junk = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head)\b.*?</(script|style|noscript|svg|head)>`)
	tags = regexp.MustCompile(`(?s)<[^>]*>`)
	gaps = regexp.MustCompile(`[ \t]*\n\s*\n\s*`)
)

func openPage(ctx context.Context, address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", errors.New("give a full web address")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); u.Hostname() == "localhost" || err == nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return "", errors.New("that address isn't public")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; agent)")
	res, err := webClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 3<<20))
	if err != nil {
		return "", err
	}
	s := string(b)
	if strings.Contains(res.Header.Get("Content-Type"), "html") {
		s = gaps.ReplaceAllString(tags.ReplaceAllString(junk.ReplaceAllString(s, " "), " "), "\n")
		s = strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'").Replace(s)
	}
	if res.StatusCode >= 400 {
		return clip(s, 2000), fmt.Errorf("the site answered %s", res.Status)
	}
	return s, nil
}
