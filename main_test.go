package main

import (
	"os"
	"path/filepath"
	"testing"

	"go.mau.fi/whatsmeow/proto/waAICommon"
	"go.mau.fi/whatsmeow/proto/waAICommonDeprecated"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestTextOf(t *testing.T) {
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{EditedMessage: &waE2E.Message{Conversation: proto.String("final")}}}
	for name, c := range map[string]struct {
		m    *waE2E.Message
		want string
	}{
		"nil":      {nil, ""},
		"plain":    {&waE2E.Message{Conversation: proto.String("hi")}, "hi"},
		"extended": {&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("ext")}}, "ext"},
		"edit":     {edit, "final"},
		"receipt":  {&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{}}, ""},
		"rich-sub": {&waE2E.Message{RichResponseMessage: &waE2E.AIRichResponseMessage{Submessages: []*waAICommonDeprecated.AIRichResponseSubMessage{
			{MessageText: proto.String("a")}, {}, {MessageText: proto.String("b")}}}}, "a\nb"},
		"rich-unified": {&waE2E.Message{RichResponseMessage: &waE2E.AIRichResponseMessage{UnifiedResponse: &waAICommon.AIRichResponseUnifiedResponse{
			Data: []byte(`{"sections":[{"view_model":{"primitive":{"text":"go-ok-13","__typename":"x"}}}]}`)}}}, "go-ok-13"},
	} {
		if got := textOf(c.m); got != c.want {
			t.Errorf("%s: textOf = %q, want %q", name, got, c.want)
		}
	}
}

func TestMediaOf(t *testing.T) {
	for name, c := range map[string]struct {
		m             *waE2E.Message
		file, caption string
		none          bool
	}{
		"text":     {m: &waE2E.Message{Conversation: proto.String("hi")}, none: true},
		"document": {m: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("posts.csv"), Caption: proto.String("78 rows")}}, file: "posts.csv", caption: "78 rows"},
		"image":    {m: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("cover")}}, file: "image.jpeg", caption: "cover"},
		"video":    {m: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4")}}, file: "video.mp4"},
		"voice":    {m: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus")}}, file: "audio.ogg"},
		"sticker":  {m: &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, file: "sticker"},
	} {
		d, file, caption := mediaOf(c.m)
		if (d == nil) != c.none || file != c.file || caption != c.caption {
			t.Errorf("%s: mediaOf = (nil=%v, %q, %q), want (nil=%v, %q, %q)", name, d == nil, file, caption, c.none, c.file, c.caption)
		}
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"posts.csv":        "ID-posts.csv",
		`..\..\evil.exe`:   "ID-evil.exe",
		"../../etc/passwd": "ID-passwd",
		`a:b*c?.csv`:       "ID-a_b_c_.csv",
		"":                 "ID-file",
		"..":               "ID-file",
	} {
		if got := safeName("ID", in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTail(t *testing.T) {
	f := filepath.Join(t.TempDir(), "chat.jsonl")
	if got := tail(f, 5); len(got) != 0 {
		t.Fatalf("missing file: got %d records", len(got))
	}
	os.WriteFile(f, []byte(`{"id":"a","text":"1"}`+"\n"+`not json`+"\n"+`{"id":"b","text":"2"}`+"\n"+`{"id":"c","text":"3"}`+"\n"+`{"id":"b","text":"2 edited"}`+"\n"), 0o600)
	got := tail(f, 2)
	if len(got) != 2 || got[0].ID != "b" || got[0].Text != "2 edited" || got[1].ID != "c" {
		t.Fatalf("tail(2) = %+v, want b (edited), c", got)
	}
}

// Streamed answers arrive as edits of one message: keep the latest text per ID, in first-seen order.
func TestResultKeepsLatestEditInOrder(t *testing.T) {
	latest := map[string]chatRec{"x": {ID: "x", Text: "final x"}, "y": {ID: "y", Text: "y"}}
	res := result("sent", []string{"x", "y"}, latest, false).(map[string]any)
	r := res["replies"].([]chatRec)
	if len(r) != 2 || r[0].Text != "final x" || r[1].ID != "y" || res["timedOut"] != false || res["sentId"] != "sent" {
		t.Fatalf("result = %+v", res)
	}
}
