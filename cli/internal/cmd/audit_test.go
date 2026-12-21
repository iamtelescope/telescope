package cmd

import (
	"slices"
	"testing"
	"time"

	"github.com/spf13/cobra"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func auditCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	c := &cobra.Command{}
	c.Flags().Duration("since", 0, "")
	c.Flags().String("from", "", "")
	if err := c.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAuditWindowIsAlwaysWholeAndPinnedForTheNextPage(t *testing.T) {
	req := &telescopev1.ListAuditEventsRequest{}
	if err := auditSince(auditCommand(t), req.ProtoReflect()); err != nil {
		t.Fatal(err)
	}
	if got := req.GetEndTime().AsTime().Sub(req.GetStartTime().AsTime()); got != auditWindow {
		t.Errorf("default window %s, want %s", got, auditWindow)
	}
	if time.Since(req.GetEndTime().AsTime()) > time.Minute {
		t.Errorf("default end %s is not now", req.GetEndTime().AsTime())
	}

	req = &telescopev1.ListAuditEventsRequest{}
	if err := auditSince(auditCommand(t, "--since", "1h"), req.ProtoReflect()); err != nil {
		t.Fatal(err)
	}
	if got := req.GetEndTime().AsTime().Sub(req.GetStartTime().AsTime()); got != time.Hour {
		t.Errorf("--since 1h gives a window of %s", got)
	}
	if err := auditSince(auditCommand(t, "--since", "1h", "--from", "now-2h"), (&telescopev1.ListAuditEventsRequest{}).ProtoReflect()); err == nil {
		t.Error("--since with --from is accepted")
	}

	drop, add := auditPin(req.ProtoReflect())
	argv := []string{"telescopectl", "audit", "list", "--since", "1h", "--to=now", "--mine", "--page-token", "old"}
	got := append(withoutFlags(withoutFlags(argv, "page-token"), drop...), add...)
	want := []string{"telescopectl", "audit", "list", "--mine",
		"--from", req.GetStartTime().AsTime().UTC().Format(time.RFC3339),
		"--to", req.GetEndTime().AsTime().UTC().Format(time.RFC3339)}
	if !slices.Equal(got, want) {
		t.Errorf("next page argv\n got %q\nwant %q", got, want)
	}
}
