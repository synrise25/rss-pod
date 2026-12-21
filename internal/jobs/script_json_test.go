package jobs

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/synrise25/rss-pod/internal/config"
)

func TestDecodeGeneratedScriptRepairsObservedLLMResponse(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "xiaoya"}, {ID: "laowang"}}
	raw := []byte(`{"title":"Codex凌晨重置，用户边骂边蹬","turns":[{"speaker\_id":"xiaoya","text":"第一轮内容不应被改变。"},{"speaker\_id":"laowang","text":"第二轮内容不应被改变。"},{"speer\_id":"laowang","text":"我送你一点甜头，你继续留下来用。"{"speaker\_id":"xiaoya","text":"但问题是，这个甜头好像大家吃得也挺急的。"}]}`)

	script, canonical, repairs, err := decodeGeneratedScript(raw, speakers)
	if err != nil {
		t.Fatalf("decodeGeneratedScript() error = %v", err)
	}
	for _, want := range []string{
		"escaped underscore",
		"turn key speer_id -> speaker_id",
		"missing delimiter between turns",
	} {
		if !slices.Contains(repairs, want) {
			t.Errorf("repairs = %#v, missing %q", repairs, want)
		}
	}
	if len(script.Turns) != 4 {
		t.Fatalf("turn count = %d, want 4", len(script.Turns))
	}
	if got := script.Turns[2]; got.SpeakerID != "laowang" || got.Text != "我送你一点甜头，你继续留下来用。" {
		t.Fatalf("repaired turn = %#v", got)
	}
	if got := script.Turns[3]; got.SpeakerID != "xiaoya" || got.Text != "但问题是，这个甜头好像大家吃得也挺急的。" {
		t.Fatalf("following turn = %#v", got)
	}
	if !json.Valid(canonical) {
		t.Fatalf("canonical response is invalid JSON: %s", canonical)
	}
}

func TestDecodeGeneratedScriptRepairsOnlyUnambiguousSyntax(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "host"}}
	raw := []byte("{\"title\":\"一期\",\"turns\":[{\"speaker_id\":\"host\",\"text\":\"第一行\n第二行\",},],}")

	script, _, repairs, err := decodeGeneratedScript(raw, speakers)
	if err != nil {
		t.Fatalf("decodeGeneratedScript() error = %v", err)
	}
	if script.Turns[0].Text != "第一行\n第二行" {
		t.Fatalf("text = %q, want original newline", script.Turns[0].Text)
	}
	for _, want := range []string{"raw control character in string", "trailing comma"} {
		if !slices.Contains(repairs, want) {
			t.Errorf("repairs = %#v, missing %q", repairs, want)
		}
	}
}

func TestDecodeGeneratedScriptDoesNotGuessContent(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "host"}}
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "unknown speaker value",
			raw:  `{"title":"一期","turns":[{"speaker_id":"hots","text":"内容"}]}`,
		},
		{
			name: "unknown turn field",
			raw:  `{"title":"一期","turns":[{"speaker":"host","text":"内容"}]}`,
		},
		{
			name: "ambiguous single quotes",
			raw:  `{'title':'一期','turns':[{'speaker_id':'host','text':'内容'}]}`,
		},
		{
			name: "conflicting typo and correct key",
			raw:  `{"title":"一期","turns":[{"speer_id":"host","speaker_id":"host","text":"内容"}]}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := decodeGeneratedScript([]byte(test.raw), speakers); err == nil {
				t.Fatal("decodeGeneratedScript() unexpectedly accepted ambiguous content")
			}
		})
	}
}

func TestDecodeGeneratedScriptLeavesValidJSONUntouched(t *testing.T) {
	speakers := []config.SpeakerConfig{{ID: "host"}}
	raw := []byte(`{"title":"一期","turns":[{"speaker_id":"host","text":"内容"}]}`)

	script, canonical, repairs, err := decodeGeneratedScript(raw, speakers)
	if err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 0 {
		t.Fatalf("valid JSON repairs = %#v, want none", repairs)
	}
	if script.Title != "一期" || string(canonical) != string(raw) {
		t.Fatalf("script/canonical changed: %#v, %s", script, canonical)
	}
}
