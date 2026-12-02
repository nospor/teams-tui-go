package main

import "testing"

func TestGroupChannelThreadsKeepsLateReplyWithItsRoot(t *testing.T) {
	// Time order, newest first — the order SetMessages used to force.
	// The Dec 2 reply belongs to the older RAJAR root, not the later press-dts thread.
	flat := []Message{
		{ID: "fix", CreatedDateTime: "2026-12-02T09:01:00Z", IsReply: true, ReplyToID: "rajar"},
		{ID: "peter", CreatedDateTime: "2026-12-01T16:06:00Z", IsReply: true, ReplyToID: "press"},
		{ID: "press", CreatedDateTime: "2026-12-01T15:14:00Z"},
		{ID: "richard", CreatedDateTime: "2026-12-01T14:50:00Z", IsReply: true, ReplyToID: "rajar"},
		{ID: "rajar", CreatedDateTime: "2026-12-01T14:48:00Z"},
	}

	got := groupChannelThreads(flat)
	// Newest thread first. The UI walks this backwards, so press-dts is on
	// top and the RAJAR thread (root, Richard, then the fix) is at the bottom.
	want := []string{"fix", "richard", "rajar", "peter", "press"}
	if ids := messageIDs(got); !sameIDs(ids, want) {
		t.Fatalf("grouped ids = %v, want %v", ids, want)
	}
	if !got[0].IsReply || got[0].ReplyToID != "rajar" {
		t.Fatalf("fix detached: %+v", got[0])
	}

	again := groupChannelThreads(got)
	if ids := messageIDs(again); !sameIDs(ids, want) {
		t.Fatalf("regroup ids = %v, want %v", ids, want)
	}
}

func TestMergeChannelMessagesRegroups(t *testing.T) {
	existing := []Message{
		{ID: "peter", CreatedDateTime: "2026-12-01T16:06:00Z", IsReply: true, ReplyToID: "press"},
		{ID: "press", CreatedDateTime: "2026-12-01T15:14:00Z"},
		{ID: "richard", CreatedDateTime: "2026-12-01T14:50:00Z", IsReply: true, ReplyToID: "rajar"},
		{ID: "rajar", CreatedDateTime: "2026-12-01T14:48:00Z"},
	}
	fresh := []Message{
		{ID: "fix", CreatedDateTime: "2026-12-02T09:01:00Z", IsReply: true, ReplyToID: "rajar"},
		{ID: "richard", CreatedDateTime: "2026-12-01T14:50:00Z", IsReply: true, ReplyToID: "rajar"},
		{ID: "rajar", CreatedDateTime: "2026-12-01T14:48:00Z"},
	}

	got := mergeChannelMessages(existing, fresh)
	want := []string{"fix", "richard", "rajar", "peter", "press"}
	if ids := messageIDs(got); !sameIDs(ids, want) {
		t.Fatalf("merged ids = %v, want %v", ids, want)
	}
}

func TestSetChannelMessagesPreservesSelection(t *testing.T) {
	app := &App{
		Messages: []Message{
			{ID: "press"},
			{ID: "rajar"},
		},
		MessageSelectionMode: true,
		MessageSelectedIndex: 1,
		NextLink:             "older",
	}
	app.SetChannelMessages([]Message{
		{ID: "fix", IsReply: true, ReplyToID: "rajar"},
		{ID: "rajar"},
		{ID: "press"},
	}, "first-page")

	if app.Messages[app.MessageSelectedIndex].ID != "rajar" {
		t.Fatalf("selection moved to %s", app.Messages[app.MessageSelectedIndex].ID)
	}
	if app.NextLink != "older" {
		t.Fatalf("next link replaced: %s", app.NextLink)
	}
	// The pane must not share its backing array with the caller.
	fresh := []Message{{ID: "fix", IsReply: true, ReplyToID: "rajar"}, {ID: "rajar"}, {ID: "press"}}
	app.SetChannelMessages(fresh, "")
	fresh[0].ID = "mutated"
	if app.Messages[0].ID != "fix" {
		t.Fatalf("visible slice aliased caller: %s", app.Messages[0].ID)
	}
}

func messageIDs(msgs []Message) []string {
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	return ids
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
