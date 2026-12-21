package gitprotocol

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var (
	fixtureRoot        string
	gitTestEnvironment = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
)

func TestMain(m *testing.M) {
	os.Exit(runWithGitFixtures(m))
}

func runWithGitFixtures(m *testing.M) (code int) {
	directory, err := os.MkdirTemp("", "git-remote-refs-gitprotocol-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(directory); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
	}()
	fixtureRoot = filepath.Join(directory, "fixtures")
	script := exec.Command("bash", "../../tests/fixture.sh", fixtureRoot)
	script.Stdout, script.Stderr = os.Stderr, os.Stderr
	if err := script.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

func fixtureURL(name string) string { return "http://fixtures/" + name + ".git" }

func exchangeWithGitHTTPBackend(t *testing.T, request HTTPRequest, protocolV2 bool) HTTPResponse {
	t.Helper()
	rest, ok := strings.CutPrefix(request.URL, "http://fixtures")
	if !ok {
		t.Fatalf("request outside fixtures: %s", request.URL)
	}
	path, query, _ := strings.Cut(rest, "?")
	command := exec.Command("git", "http-backend")
	command.Env = append(os.Environ(), gitTestEnvironment...)
	command.Env = append(command.Env,
		"GIT_PROJECT_ROOT="+fixtureRoot,
		"GIT_HTTP_EXPORT_ALL=1",
		"PATH_INFO="+path,
		"QUERY_STRING="+query,
		"REQUEST_METHOD="+request.Method.String(),
		"CONTENT_LENGTH="+strconv.Itoa(len(request.Body)),
	)
	for _, header := range request.Headers {
		switch {
		case header.Name == "Content-Type":
			command.Env = append(command.Env, "CONTENT_TYPE="+header.Value)
		case header.Name == "Git-Protocol" && protocolV2:
			command.Env = append(command.Env, "HTTP_GIT_PROTOCOL="+header.Value)
		}
	}
	command.Stdin = bytes.NewReader(request.Body)
	output, err := command.Output()
	var exitError *exec.ExitError
	if err != nil && !errors.As(err, &exitError) {
		t.Fatalf("git http-backend: %v", err)
	}
	head, body, found := bytes.Cut(output, []byte("\r\n\r\n"))
	if !found {
		t.Fatalf("git http-backend wrote no header block: %q", output)
	}
	response := HTTPResponse{Status: 200, Body: body}
	for line := range strings.SplitSeq(string(head), "\r\n") {
		name, value, _ := strings.Cut(line, ": ")
		switch strings.ToLower(name) {
		case "status":
			status, err := strconv.ParseUint(value[:3], 10, 16)
			if err != nil {
				t.Fatal(err)
			}
			response.Status = uint16(status)
		case "content-type":
			response.ContentType = SomeValue(value)
		}
	}
	return response
}

func fixtureRevision(t *testing.T, name, revision string) ObjectID {
	t.Helper()
	command := exec.Command("git", "-C", filepath.Join(fixtureRoot, name+".git"), "rev-parse", revision)
	command.Env = append(os.Environ(), gitTestEnvironment...)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("rev-parse %s: %v", revision, err)
	}
	return mustParseObjectID(t, strings.TrimSpace(string(output)))
}

func fixtureRemote(t *testing.T, name string) *Remote {
	t.Helper()
	remote, err := NewRemote(fixtureURL(name))
	if err != nil {
		t.Fatal(err)
	}
	return remote
}

func discoverFixture(t *testing.T, name string, protocolV2 bool) (Discovery, error) {
	t.Helper()
	return ParseDiscovery(exchangeWithGitHTTPBackend(t, fixtureRemote(t, name).DiscoveryRequest(), protocolV2))
}

func fixtureCapabilities(t *testing.T, name string) Capabilities {
	t.Helper()
	discovery, err := discoverFixture(t, name, true)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := discovery.(ProtocolV2Discovery)
	if !ok {
		t.Fatalf("expected protocol v2, got %#v", discovery)
	}
	return v2.Capabilities
}

func listFixture(t *testing.T, name string, prefixes ...string) RefList {
	t.Helper()
	capabilities := fixtureCapabilities(t, name)
	request, err := fixtureRemote(t, name).LsRefsRequest(capabilities, prefixes)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseLsRefs(capabilities, exchangeWithGitHTTPBackend(t, request, true), prefixes)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func fetchFixture(t *testing.T, name string, wants ...ObjectID) (Fetched, error) {
	t.Helper()
	capabilities := fixtureCapabilities(t, name)
	request, err := fixtureRemote(t, name).FetchRequest(capabilities, wants)
	if err != nil {
		return Fetched{}, err
	}
	return ParseFetch(t.Context(), capabilities, exchangeWithGitHTTPBackend(t, request, true), wants, DefaultLimits())
}

func fetchedObjectByID(t *testing.T, fetched Fetched, id ObjectID) Object {
	t.Helper()
	for _, entry := range fetched.Objects {
		if entry.ID == id {
			return entry.Object
		}
	}
	t.Fatalf("pack lacks %s", id)
	return nil
}
