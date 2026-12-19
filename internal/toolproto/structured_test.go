package toolproto

import (
	"encoding/json"
	"strings"
	"testing"
)

func makeStagedManuscriptRF(t *testing.T) *ResponseFormat {
	t.Helper()
	rf, err := NormalizeResponseFormat(map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "staged_manuscript_6",
			"strict": true,
			"schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"seg_1":         map[string]any{"type": "string"},
					"seg_2":         map[string]any{"type": "string"},
					"tw_postscript": map[string]any{"type": "string"},
				},
				"required":             []any{"seg_1", "seg_2", "tw_postscript"},
				"additionalProperties": false,
			},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeResponseFormat: %v", err)
	}
	return rf
}

func TestValidateStructuredOutputZeroTouchPreservesKeyOrderAndHTML(t *testing.T) {
	rf := makeStagedManuscriptRF(t)
	// Deliberately non-alphabetical key order + literal XML/HTML tags inside string values.
	raw := `{"tw_postscript":"<summary>完</summary>","seg_1":"<p>第一段</p>","seg_2":"第二段"}`
	got, err := ValidateStructuredOutput(raw, rf)
	if err != nil {
		t.Fatalf("ValidateStructuredOutput failed: %v", err)
	}
	if got != raw {
		t.Fatalf("expected byte-for-byte preservation:\n got: %s\nwant: %s", got, raw)
	}
}

func TestValidateStructuredOutputInPlaceLexicalRepairPreservesStructure(t *testing.T) {
	rf := makeStagedManuscriptRF(t)
	// Raw unescaped newlines + tab inside strings + trailing comma + non-alphabetical key order + HTML tags.
	raw := "{\n  \"seg_1\": \"<scene>第一段第一行\n第一段第二行\t带制表符</scene>\",\n  \"seg_2\": \"第二段\",\n  \"tw_postscript\": \"附言\",\n}"
	got, err := ValidateStructuredOutput(raw, rf)
	if err != nil {
		t.Fatalf("ValidateStructuredOutput lenient repair failed: %v", err)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("repaired output is not strict RFC 8259 JSON: %s", got)
	}
	// Key order must remain seg_1 -> seg_2 -> tw_postscript, and <scene> must NOT be escaped to \u003c.
	i1 := strings.Index(got, `"seg_1"`)
	i2 := strings.Index(got, `"seg_2"`)
	i3 := strings.Index(got, `"tw_postscript"`)
	if !(i1 >= 0 && i1 < i2 && i2 < i3) {
		t.Fatalf("key order not preserved: %s", got)
	}
	if !strings.Contains(got, "<scene>") || strings.Contains(got, `\u003c`) {
		t.Fatalf("HTML/XML tags were unnecessarily escaped: %s", got)
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if decoded["seg_1"] != "<scene>第一段第一行\n第一段第二行\t带制表符</scene>" {
		t.Fatalf("unexpected decoded seg_1: %q", decoded["seg_1"])
	}
}

func TestValidateStructuredOutputExtractsOutsideThinkAndProse(t *testing.T) {
	rf := makeStagedManuscriptRF(t)

	t.Run("think block with draft json plus final fenced block", func(t *testing.T) {
		raw := "<think>\n草稿：{\"seg_1\":\"草稿\",\"seg_2\":\"草稿\",\"tw_postscript\":\"草稿\"}\n</think>\n好的，按要求输出：\n```json\n{\"seg_1\":\"正式第一段\n换行\",\"seg_2\":\"正式第二段\",\"tw_postscript\":\"正式附言\"}\n```\n以上。"
		got, err := ValidateStructuredOutput(raw, rf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var m map[string]string
		if err := json.Unmarshal([]byte(got), &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if m["seg_1"] != "正式第一段\n换行" || m["tw_postscript"] != "正式附言" {
			t.Fatalf("picked wrong candidate: %+v", m)
		}
	})

	t.Run("prose with stray braces before balanced json", func(t *testing.T) {
		raw := "先说明 {占位}，正文如下：\n{\"seg_1\":\"A\",\"seg_2\":\"B\",\"tw_postscript\":\"C\"}\n完成。"
		got, err := ValidateStructuredOutput(raw, rf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != `{"seg_1":"A","seg_2":"B","tw_postscript":"C"}` {
			t.Fatalf("unexpected extracted json: %q", got)
		}
	})

	t.Run("stray outer brace wrapping valid inner json", func(t *testing.T) {
		raw := "{外层说明 {\"seg_1\":\"A\",\"seg_2\":\"B\",\"tw_postscript\":\"C\"} 结尾}"
		got, err := ValidateStructuredOutput(raw, rf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != `{"seg_1":"A","seg_2":"B","tw_postscript":"C"}` {
			t.Fatalf("unexpected extracted json: %q", got)
		}
	})

	t.Run("unclosed think tag fallback still extracts json", func(t *testing.T) {
		raw := "<think>忘了闭合思考标签\n{\"seg_1\":\"X\",\"seg_2\":\"Y\",\"tw_postscript\":\"Z\"}"
		got, err := ValidateStructuredOutput(raw, rf)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != `{"seg_1":"X","seg_2":"Y","tw_postscript":"Z"}` {
			t.Fatalf("unexpected extracted json: %q", got)
		}
	})

	t.Run("schema violation reports schema bad not json bad", func(t *testing.T) {
		raw := "说明：\n{\"seg_1\":\"缺字段\"}"
		_, err := ValidateStructuredOutput(raw, rf)
		if err == nil {
			t.Fatal("expected schema error")
		}
		pe, ok := err.(*ProtoError)
		if !ok || pe.Code != "ROBIN_STRUCTURED_SCHEMA_BAD" {
			t.Fatalf("expected ROBIN_STRUCTURED_SCHEMA_BAD, got %v", err)
		}
	})

	t.Run("pure chinese prose without json still errors cleanly", func(t *testing.T) {
		_, err := ValidateStructuredOutput("抱歉，我无法按要求输出内容。", rf)
		if err == nil {
			t.Fatal("expected error on pure prose")
		}
	})
}

func TestUpstreamBuiltInPromptInstructionsPreserved(t *testing.T) {
	rf := makeStagedManuscriptRF(t)
	if got := BuildStructuredInstruction(rf); !strings.Contains(got, "## Required JSON Schema Output (staged_manuscript_6)") {
		t.Fatalf("expected original BuildStructuredInstruction preserved, got %q", got)
	}
	if got := BuildToolInstruction(nil); !strings.Contains(got, "External tool execution is disabled for this turn") {
		t.Fatalf("expected original BuildToolInstruction(nil) preserved, got %q", got)
	}
}

func makeNestedSegmentRF(t *testing.T) *ResponseFormat {
	t.Helper()
	rf, err := NormalizeResponseFormat(map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "staged_nested_manuscript",
			"strict": true,
			"schema": map[string]any{
				"type":     "object",
				"required": []any{"seg_1", "seg_2"},
				"properties": map[string]any{
					"seg_1": map[string]any{
						"type":     "object",
						"required": []any{"beat", "text"},
						"properties": map[string]any{
							"beat": map[string]any{"type": "string"},
							"text": map[string]any{"type": "string"},
						},
					},
					"seg_2": map[string]any{
						"type":     "object",
						"required": []any{"beat", "text"},
						"properties": map[string]any{
							"beat": map[string]any{"type": "string"},
							"text": map[string]any{"type": "string"},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeResponseFormat: %v", err)
	}
	return rf
}

func TestValidateStructuredOutputDoesNotMaskRootErrorWithNestedObject(t *testing.T) {
	rf := makeNestedSegmentRF(t)

	t.Run("truncated outer json reports EOF not missing seg_1", func(t *testing.T) {
		raw := `{"seg_1":{"beat":"Opening blend plan, header tags, and cherry step-down","text":"<blend>\n[听]\n- 人物指代与要点..."},"seg_2":{"beat":"Next","text":"琴前三步处未`
		_, err := ValidateStructuredOutput(raw, rf)
		if err == nil {
			t.Fatal("expected error for truncated outer json")
		}
		pe, ok := err.(*ProtoError)
		if !ok || pe.Code != "ROBIN_STRUCTURED_JSON_BAD" {
			t.Fatalf("expected ROBIN_STRUCTURED_JSON_BAD, got %v", err)
		}
		if strings.Contains(err.Error(), "missing required property: seg_1") {
			t.Fatalf("nested seg_1 sub-object masked root truncation error: %v", err)
		}
		if !strings.Contains(err.Error(), "unexpected EOF") {
			t.Fatalf("expected unexpected EOF diagnostic, got %v", err)
		}
	})

	t.Run("unescaped quote in later segment reports syntax error with byte offset", func(t *testing.T) {
		raw := `{"seg_1":{"beat":"Opening","text":"ok"},"seg_2":{"beat":"Next","text":"她说"你好"然后走了"}}`
		_, err := ValidateStructuredOutput(raw, rf)
		if err == nil {
			t.Fatal("expected syntax error")
		}
		pe, ok := err.(*ProtoError)
		if !ok || pe.Code != "ROBIN_STRUCTURED_JSON_BAD" {
			t.Fatalf("expected ROBIN_STRUCTURED_JSON_BAD, got %v", err)
		}
		if strings.Contains(err.Error(), "missing required property: seg_1") {
			t.Fatalf("nested seg_1 sub-object masked syntax error: %v", err)
		}
		if !strings.Contains(err.Error(), "at byte") {
			t.Fatalf("expected byte offset in syntax error, got %v", err)
		}
	})

	t.Run("think tag before truncated outer json reports EOF not invalid char lt or missing seg_1", func(t *testing.T) {
		raw := "<think>先构思</think>\n" + `{"seg_1":{"beat":"Opening","text":"ok"},"seg_2":{"beat":"Next","text":"truncated`
		_, err := ValidateStructuredOutput(raw, rf)
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "missing required property: seg_1") || strings.Contains(err.Error(), "'<'") {
			t.Fatalf("expected real EOF error after <think>, got %v", err)
		}
		if !strings.Contains(err.Error(), "unexpected EOF") {
			t.Fatalf("expected unexpected EOF, got %v", err)
		}
	})

	t.Run("prose before truncated outer json does not harvest nested child objects", func(t *testing.T) {
		raw := "好的，以下是输出：\n" + `{"seg_1":{"beat":"Opening","text":"ok"},"items":[{"a":1},{"b":2}],"seg_2":{"beat":"Next","text":"truncated`
		_, err := ValidateStructuredOutput(raw, rf)
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), "missing required property: seg_1") {
			t.Fatalf("nested child masked error: %v", err)
		}
		if !strings.Contains(err.Error(), "unexpected EOF") {
			t.Fatalf("expected unexpected EOF, got %v", err)
		}
	})

	t.Run("json_object does not silently return inner sub-object when outer json is truncated", func(t *testing.T) {
		rfObj := &ResponseFormat{Type: "json_object"}
		raw := `{"seg_1":{"beat":"Opening","text":"ok"},"seg_2":{"beat":"Next","text":"truncated`
		out, err := ValidateStructuredOutput(raw, rfObj)
		if err == nil {
			t.Fatalf("json_object silently returned corrupted inner object: %q", out)
		}
		if !strings.Contains(err.Error(), "unexpected EOF") {
			t.Fatalf("expected unexpected EOF, got %v", err)
		}
	})
}

func TestValidateStructuredOutputRepairsInvalidEscapesInPlace(t *testing.T) {
	rf := makeNestedSegmentRF(t)
	raw := `{"seg_1":{"beat":"Opening","text":"it\'s fine, \_italic\_ and \user and \u4e2d and \\'keep"},"seg_2":{"beat":"Next","text":"path C:\Users\demo and \*bold\*"}}`
	got, err := ValidateStructuredOutput(raw, rf)
	if err != nil {
		t.Fatalf("expected invalid escapes to be repaired cleanly, got err=%v", err)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("repaired output is not valid JSON: %s", got)
	}
	var decoded struct {
		Seg1 struct {
			Beat string `json:"beat"`
			Text string `json:"text"`
		} `json:"seg_1"`
		Seg2 struct {
			Beat string `json:"beat"`
			Text string `json:"text"`
		} `json:"seg_2"`
	}
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("unmarshal repaired json: %v", err)
	}
	want1 := `it's fine, \_italic\_ and \user and 中 and \'keep`
	if decoded.Seg1.Text != want1 {
		t.Fatalf("seg_1.text mismatch:\n got: %q\nwant: %q", decoded.Seg1.Text, want1)
	}
	want2 := `path C:\Users\demo and \*bold\*`
	if decoded.Seg2.Text != want2 {
		t.Fatalf("seg_2.text mismatch:\n got: %q\nwant: %q", decoded.Seg2.Text, want2)
	}
}
