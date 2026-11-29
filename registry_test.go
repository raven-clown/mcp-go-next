package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raven-clown/mcp-go-next/jsonrpc"
	"github.com/raven-clown/mcp-go-next/protocol"
)

func setTools(s *Server, names ...string) {
	s.update(func(sn *snapshot) {
		for _, n := range names {
			sn.tools.items[n] = toolEntry{tool: protocol.Tool{Name: n}}
		}
	}, changeTools)
}

// callTools sends tools/list through HandleMessage and returns the result, or the JSON-RPC error
// code. It does not use t, so goroutines can call it.
func callTools(s *Server, id int64, cursor string) (*protocol.ListToolsResult, int, error) {
	params := `{"_meta":` + testMeta + `}`
	if cursor != "" {
		b, _ := json.Marshal(cursor)
		params = `{"cursor":` + string(b) + `,"_meta":` + testMeta + `}`
	}
	msg := &jsonrpc.Message{ID: idOf(id), Method: protocol.MethodToolsList, Params: json.RawMessage(params)}
	resp := HandleMessage(context.Background(), s, msg, nil, nil)
	if resp == nil {
		return nil, 0, errors.New("no response")
	}
	if resp.Error != nil {
		return nil, resp.Error.Code, nil
	}
	var res protocol.ListToolsResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return nil, 0, err
	}
	return &res, 0, nil
}

func listTools(t *testing.T, s *Server, cursor string) *protocol.ListToolsResult {
	t.Helper()
	res, code, err := callTools(s, 1, cursor)
	if err != nil || code != 0 {
		t.Fatalf("tools/list: code %d, err %v", code, err)
	}
	return res
}

func toolNames(res *protocol.ListToolsResult) []string {
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestListSortedAndPaged(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(100))
	var names []string
	for i := 249; i >= 0; i-- {
		names = append(names, fmt.Sprintf("t%03d", i))
	}
	setTools(s, names...)

	var all []string
	var sizes []int
	cursor := ""
	for range 10 {
		res := listTools(t, s, cursor)
		sizes = append(sizes, len(res.Tools))
		all = append(all, toolNames(res)...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if fmt.Sprint(sizes) != "[100 100 50]" {
		t.Fatalf("page sizes = %v", sizes)
	}
	if !sort.StringsAreSorted(all) {
		t.Fatalf("names are not ascending: %v", all[:5])
	}
	seen := map[string]bool{}
	for _, n := range all {
		if seen[n] {
			t.Fatalf("duplicate %s", n)
		}
		seen[n] = true
	}
	if all[0] != "t000" || all[249] != "t249" {
		t.Fatalf("first %s, last %s", all[0], all[249])
	}
}

func TestCursorStableAcrossAdds(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(100))
	var names []string
	for i := range 200 {
		names = append(names, fmt.Sprintf("b%03d", i))
	}
	setTools(s, names...)

	first := listTools(t, s, "")
	setTools(s, "a000", "zzz")
	second := listTools(t, s, first.NextCursor)
	third := listTools(t, s, second.NextCursor)

	got := strings.Join(append(toolNames(second), toolNames(third)...), ",")
	var want []string
	for i := 100; i < 200; i++ {
		want = append(want, fmt.Sprintf("b%03d", i))
	}
	want = append(want, "zzz")
	if got != strings.Join(want, ",") {
		t.Fatalf("pages after the cursor = %s", got)
	}
	if third.NextCursor != "" {
		t.Fatalf("last page has nextCursor %q", third.NextCursor)
	}
}

func TestInvalidCursor(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	setTools(s, "a")
	_, code, err := callTools(s, 1, "!!!")
	if err != nil || code != -32602 {
		t.Fatalf("code %d, err %v; want -32602", code, err)
	}
}

func TestEmptyListEncodesArray(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	resp := HandleMessage(context.Background(), s, requestMessage(t, 1, protocol.MethodToolsList, `{}`), nil, nil)
	if !strings.Contains(string(mustEncode(t, resp)), `"tools":[]`) {
		t.Fatalf("empty list = %s", mustEncode(t, resp))
	}
}

func TestConcurrentRegisterAndList(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(10))
	setTools(s, "seed")
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for w := range 20 {
		wg.Go(func() {
			for i := range 50 {
				name := fmt.Sprintf("w%02d-%02d", w, i)
				setTools(s, name)
				if i%2 == 1 {
					s.RemoveTool(name)
				}
			}
		})
		wg.Go(func() {
			for range 20 {
				cursor, prev := "", ""
				for {
					res, code, err := callTools(s, 1, cursor)
					if err != nil || code != 0 {
						errs <- fmt.Errorf("tools/list: code %d, err %v", code, err)
						return
					}
					for _, name := range toolNames(res) {
						if name <= prev {
							errs <- fmt.Errorf("%q after %q: not sorted or duplicated", name, prev)
							return
						}
						prev = name
					}
					if res.NextCursor == "" {
						break
					}
					cursor = res.NextCursor
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestRemoveTool(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	setTools(s, "a", "b", "c")
	s.RemoveTool("b")
	s.RemoveTool("missing")
	if got := strings.Join(toolNames(listTools(t, s, "")), ","); got != "a,c" {
		t.Fatalf("after RemoveTool = %s", got)
	}
}

func TestRemoveEachKind(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	s.update(func(sn *snapshot) {
		sn.prompts.items["p"] = protocol.Prompt{Name: "p"}
		sn.resources.items["file:///a"] = protocol.Resource{URI: "file:///a", Name: "a"}
		sn.templates.items["file:///{x}"] = protocol.ResourceTemplate{URITemplate: "file:///{x}", Name: "x"}
	}, changePrompts, changeResources)
	s.RemovePrompt("p")
	s.RemoveResource("file:///a")
	s.RemoveResourceTemplate("file:///{x}")
	sn := s.reg.current()
	if len(sn.prompts.keys)+len(sn.resources.keys)+len(sn.templates.keys) != 0 {
		t.Fatalf("keys left after removal: %v %v %v", sn.prompts.keys, sn.resources.keys, sn.templates.keys)
	}
}

func TestOtherListsPage(t *testing.T) {
	tests := []struct {
		name   string
		method string
		key    string
		add    func(*snapshot)
	}{
		{"prompts", protocol.MethodPromptsList, "prompts", func(sn *snapshot) {
			for _, n := range []string{"p1", "p2", "p3"} {
				sn.prompts.items[n] = protocol.Prompt{Name: n}
			}
		}},
		{"resources", protocol.MethodResourcesList, "resources", func(sn *snapshot) {
			for _, u := range []string{"file:///1", "file:///2", "file:///3"} {
				sn.resources.items[u] = protocol.Resource{URI: u, Name: u}
			}
		}},
		{"templates", protocol.MethodResourceTemplatesList, "resourceTemplates", func(sn *snapshot) {
			for _, u := range []string{"a:{x}", "b:{x}", "c:{x}"} {
				sn.templates.items[u] = protocol.ResourceTemplate{URITemplate: u, Name: u}
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(2))
			s.update(tt.add)
			call := func(params string) map[string]json.RawMessage {
				resp := HandleMessage(context.Background(), s, requestMessage(t, 1, tt.method, params), nil, nil)
				if resp.Error != nil {
					t.Fatal(resp.Error)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(resp.Result, &fields); err != nil {
					t.Fatal(err)
				}
				return fields
			}
			first := call(`{}`)
			var items []json.RawMessage
			var next string
			if err := json.Unmarshal(first[tt.key], &items); err != nil || len(items) != 2 {
				t.Fatalf("first page = %s, %v", first[tt.key], err)
			}
			if err := json.Unmarshal(first["nextCursor"], &next); err != nil || next == "" {
				t.Fatalf("first page nextCursor = %s, %v", first["nextCursor"], err)
			}
			second := call(`{"cursor":"` + next + `"}`)
			if err := json.Unmarshal(second[tt.key], &items); err != nil || len(items) != 1 {
				t.Fatalf("second page = %s, %v", second[tt.key], err)
			}
			if _, ok := second["nextCursor"]; ok {
				t.Fatalf("last page has nextCursor %s", second["nextCursor"])
			}
		})
	}
}

func TestPageSizeDefault(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(0))
	var names []string
	for i := range 150 {
		names = append(names, fmt.Sprintf("t%03d", i))
	}
	setTools(s, names...)
	if got := len(listTools(t, s, "").Tools); got != 100 {
		t.Fatalf("first page with page size 0 has %d items, want 100", got)
	}
}

func TestOnChangeHearsEachKind(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	var got []changeKind
	s.onChange = func(k changeKind) { got = append(got, k) }
	setTools(s, "a")
	s.RemovePrompt("missing")
	s.RemoveResource("missing")
	if want := []changeKind{changeTools, changePrompts, changeResources}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
}

func TestRequestKeepsSnapshot(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	setTools(s, "a")
	s.HandleMethod("x.example/mutate", HandlerFunc(func(ctx context.Context, req *Request) (protocol.Result, error) {
		setTools(s, "late")
		if _, ok := req.reg.tools.items["late"]; ok {
			return nil, errors.New("the request saw a change made after it started")
		}
		return nil, nil
	}))
	resp := HandleMessage(context.Background(), s, requestMessage(t, 1, "x.example/mutate", `{}`), nil, nil)
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	if got := strings.Join(toolNames(listTools(t, s, "")), ","); got != "a,late" {
		t.Fatalf("after the request = %s", got)
	}
}

func TestCursorSurvivesRemovedKey(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(100))
	var names []string
	for i := range 200 {
		names = append(names, fmt.Sprintf("b%03d", i))
	}
	setTools(s, names...)
	first := listTools(t, s, "")
	s.RemoveTool("b100")
	second := listTools(t, s, first.NextCursor)
	got := toolNames(second)
	if len(got) != 99 || got[0] != "b101" || got[98] != "b199" || second.NextCursor != "" {
		t.Fatalf("page after the removed cursor key: %d items, first %s, last %s, next %q",
			len(got), got[0], got[len(got)-1], second.NextCursor)
	}
}

func TestHugePageSizeDoesNotOverflow(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithPageSize(math.MaxInt))
	setTools(s, "a", "b", "c")
	cursor := base64.RawURLEncoding.EncodeToString([]byte("a"))
	res, code, err := callTools(s, 1, cursor)
	if err != nil || code != 0 || strings.Join(toolNames(res), ",") != "b,c" {
		t.Fatalf("page after a with a huge page size: code %d, err %v", code, err)
	}
}

func TestUpdatePanicReleasesLock(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	func() {
		defer func() { _ = recover() }()
		s.update(func(*snapshot) { panic("boom") })
	}()
	done := make(chan struct{})
	go func() {
		setTools(s, "after")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the registry stayed locked after a panic in update")
	}
}

func BenchmarkRegisterOneByOne(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		b.Run(fmt.Sprintf("tools=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				s := NewServer(Info{Name: "t", Version: "1"})
				for i := range n {
					name := fmt.Sprintf("t%06d", i)
					s.update(func(sn *snapshot) { sn.tools.items[name] = toolEntry{tool: protocol.Tool{Name: name}} }, changeTools)
				}
			}
		})
	}
}
