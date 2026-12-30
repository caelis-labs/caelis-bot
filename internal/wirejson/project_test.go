package wirejson

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHugeToolPayloadDoesNotConsumeProjectionOrFollowingApproval(t *testing.T) {
	image := strings.Repeat("x", 14<<20)
	frame := `{"method":"item/completed","params":{"threadId":"owner","turnId":"turn","item":{"id":"tool","type":"mcpToolCall","result":{"content":[{"type":"image","data":"` + image + `"}]},"status":"completed"}}}`
	approval := `{"id":"approval-original","method":"mcpServer/elicitation/request","params":{"requestedSchema":{"properties":{"result":{"type":"string"},"url":{"type":"string"}}},"_meta":{"persist":["once","session","always","deny"]}}}`
	r := bufio.NewReaderSize(strings.NewReader(frame+"\n"+approval+"\n"), 64<<10)
	out, header, err := ReadLine(r)
	if err != nil || header.Method != "item/completed" || len(out) > 1024 || bytes.Contains(out, []byte("content")) {
		t.Fatal("tool bytes entered projection", len(out), err)
	}
	next, h, err := ReadLine(r)
	if err != nil || string(h.ID) != `"approval-original"` || string(next) != approval {
		t.Fatal("native approval authority changed", err, string(next))
	}
}

func TestOversizedProseIsDrainedAndOriginalIDRetainedInAnyOrder(t *testing.T) {
	for _, tail := range []bool{false, true} {
		payload := `"result":{"text":"` + strings.Repeat("x", maxWireFrame+100) + `"}`
		original := `"id":"original"`
		if tail {
			payload += "," + original
		} else {
			payload = original + "," + payload
		}
		r := bufio.NewReader(strings.NewReader("{" + payload + "}\n" + `{"id":"next","result":true}`))
		_, h, err := ReadLine(r)
		if !errors.Is(err, ErrTooLarge) || string(h.ID) != `"original"` {
			t.Fatal("lost correlation", h, err)
		}
		out, h, err := ReadLine(r)
		if err != nil || string(h.ID) != `"next"` || !json.Valid(out) {
			t.Fatal("oversize poisoned next frame", h, err)
		}
	}
}

func TestNativeHumanTextSurvivesImageOmissionAndEscapes(t *testing.T) {
	data := `{"result":{"data":[{"id":"turn","items":[{"id":"user","type":"userMessage","content":[{"type":"text","text":"hello \\"},{"type":"image","url":"data:image/png;base64,` + strings.Repeat("x", 10<<20) + `"}]}]}]},"id":1}`
	out, _, err := ReadLine(bufio.NewReader(strings.NewReader(data)))
	if err != nil || len(out) > 512 || !bytes.Contains(out, []byte("hello")) || bytes.Contains(out, []byte("base64,")) {
		t.Fatal(len(out), err)
	}
}

func TestMalformedJSONLDoesNotWaitForAnotherFrame(t *testing.T) {
	_, _, err := ReadLine(bufio.NewReader(strings.NewReader("{\"id\":1,\"result\":\n{\"id\":2,\"result\":true}\n")))
	if !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestCaelisCommandEvidenceIsRetainedWhileToolBytesAreOmitted(t *testing.T) {
	data := `{"update":{"sessionUpdate":"tool_call_update","rawInput":{"action":"wait","command":"private"},"rawOutput":{"handle":"original-command","state":"working","tasks":[{"id":"original-task"}],"stdout":"` + strings.Repeat("x", 14<<20) + `"},"content":[{"type":"text","text":"private tool bytes"}]}}`
	out, _, err := Read(bufio.NewReader(strings.NewReader(data)))
	if err != nil || len(out) > 512 || !bytes.Contains(out, []byte("original-command")) || !bytes.Contains(out, []byte("original-task")) || bytes.Contains(out, []byte("private")) {
		t.Fatal(len(out), string(out), err)
	}
}

func TestLargeQuotedToolResultDoesNotLoseFollowingCommandEvidence(t *testing.T) {
	data := `{"update":{"sessionUpdate":"tool_call_update","rawOutput":{"result":"` + strings.Repeat(`escaped \"output\" `, 1<<20) + `","handle":"original-command","state":"completed"}}}`
	out, _, err := Read(bufio.NewReader(strings.NewReader(data)))
	if err != nil || len(out) > 512 || !json.Valid(out) || !bytes.Contains(out, []byte("original-command")) || !bytes.Contains(out, []byte("completed")) {
		t.Fatal("lost original command evidence", len(out), err)
	}
}

func TestWorkerDisplayAdmitsOnlyBoundedOwnedOutput(t *testing.T) {
	command := `{"result":{"items":[{"id":"call","aggregatedOutput":"stdout","arguments":{"secret":true}}]},"id":4}`
	allowed := func(h Header) bool { return h.Method == "" && string(h.ID) == "4" }
	got, _, err := ReadCommandResult(bufio.NewReader(strings.NewReader(command)), true, allowed)
	if err != nil || !strings.Contains(string(got), "stdout") || strings.Contains(string(got), "secret") {
		t.Fatalf("owned RPC projection %s, %v", got, err)
	}
	got, _, err = ReadCommandResult(bufio.NewReader(strings.NewReader(strings.Replace(command, `"id":4`, `"id":5`, 1))), true, allowed)
	if err != nil || strings.Contains(string(got), "stdout") {
		t.Fatalf("unowned RPC projection %s, %v", got, err)
	}
	huge := strings.Replace(command, "stdout", strings.Repeat("x", 64<<10), 1)
	got, _, err = ReadCommandResult(bufio.NewReader(strings.NewReader(huge)), true, allowed)
	if err != nil || !strings.Contains(string(got), strings.Repeat("x", 500)) || !strings.Contains(string(got), "…") || len(got) > 33<<10 {
		t.Fatalf("command output was unbounded (%d bytes, %v)", len(got), err)
	}

	caelis := `{"events":[{"update":{"sessionUpdate":"tool_call_update","toolCallId":"call","content":[{"type":"content","content":{"type":"text","text":"original tool output"}},{"type":"content","content":{"type":"image","data":"private-image"}}]}}]}`
	got, _, err = ReadWorkerFeed(bufio.NewReader(strings.NewReader(caelis)))
	if err != nil || !strings.Contains(string(got), "original tool output") || strings.Contains(string(got), "private-image") {
		t.Fatalf("owned feed projection %s, %v", got, err)
	}
	got, _, err = Read(bufio.NewReader(strings.NewReader(caelis)))
	if err != nil || strings.Contains(string(got), "original tool output") {
		t.Fatalf("resident feed contains tool output %s, %v", got, err)
	}
}

func TestWorkerScriptDisplayProjection(t *testing.T) {
	const sample = `{"update":{"rawInput":{"code":"return 42","file":"fixture.js","input":"private-input","command":"private-command"},"rawOutput":{"action":"wait","stdout":"private-output"}}}`
	for _, read := range []struct {
		worker bool
		fn     func(*bufio.Reader) ([]byte, Header, error)
	}{{true, ReadWorkerFeed}, {false, Read}} {
		got, _, err := read.fn(bufio.NewReader(strings.NewReader(sample)))
		if err != nil || strings.Contains(string(got), "private-") {
			t.Fatal("unexpected script projection", err)
		}
		for _, field := range []string{"return 42", "fixture.js", "wait"} {
			if strings.Contains(string(got), field) != read.worker {
				t.Fatal("incorrect display scope", field)
			}
		}
	}
	huge := strings.Replace(sample, "return 42", strings.Repeat("x", 1<<20), 1)
	got, _, err := ReadWorkerFeed(bufio.NewReader(strings.NewReader(huge)))
	if err != nil || len(got) > 256 || !strings.Contains(string(got), "fixture.js") {
		t.Fatal("oversized source affected the rest of the row")
	}
}

func TestWorkerFeedRetainsRawOutputExitCodeWithoutResidentLeak(t *testing.T) {
	const sample = `{"events":[{"update":{"sessionUpdate":"tool_call_update","toolCallId":"cmd","kind":"execute","rawInput":{"command":"private-command"},"rawOutput":{"output":"private-output","stdout":"private-stdout","result":"abc\n","exit_code":0,"exitCode":2}}}]}`
	got, _, err := ReadWorkerFeed(bufio.NewReader(strings.NewReader(sample)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"result":"abc\n"`, `"exit_code":0`, `"exitCode":2`} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("ReadWorkerFeed dropped %s: %s", want, got)
		}
	}
	for _, forbidden := range []string{"private-command", "private-output", "private-stdout"} {
		if strings.Contains(string(got), forbidden) {
			t.Fatalf("ReadWorkerFeed leaked %s: %s", forbidden, got)
		}
	}
	resident, _, err := Read(bufio.NewReader(strings.NewReader(sample)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(resident), `"exit_code"`) || strings.Contains(string(resident), `"exitCode"`) {
		t.Fatalf("resident Read retained worker-only exit code: %s", resident)
	}
}

func TestCommandProjectionLateIDBudget(t *testing.T) {
	item := `{"aggregatedOutput":"` + strings.Repeat("x", 32<<10) + `","type":"commandExecution"}`
	frame := `{"result":{"items":[` + strings.Repeat(item+",", 257) + `{"type":"imageGeneration","result":"` + strings.Repeat("y", 1<<20) + `"},{"aggregatedOutput":null}]},"id":42}`
	for _, allow := range []bool{false, true} {
		r := bufio.NewReader(strings.NewReader(frame + "\n" + `{"id":43,"result":{}}`))
		data, h, err := ReadCommandResult(r, true, func(h Header) bool { return string(h.ID) == "42" && allow })
		if allow {
			if !errors.Is(err, ErrTooLarge) {
				t.Fatal(err)
			}
		} else if err != nil || !json.Valid(data) || bytes.Contains(data, []byte("aggregatedOutput")) || bytes.Count(data, []byte("commandExecution")) != 257 {
			t.Fatal(err, len(data))
		}
		if string(h.ID) != "42" {
			t.Fatal(h)
		}
		if _, next, err := ReadLine(r); err != nil || string(next.ID) != "43" {
			t.Fatal(next, err)
		}
	}
}
