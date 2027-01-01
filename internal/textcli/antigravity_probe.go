package textcli

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Eleanor1018/NoraAPI/internal/account"
	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Only login --status is on the request path. Model and quota checks make
// network calls and are performed by the serialized subscription monitor.
func (r Runner) agyIdentity(ctx context.Context, s session) error {
	before, err := os.Lstat(r.agyLoginFile())
	if err != nil || !before.Mode().IsRegular() {
		return turn.ErrUnavailable
	}
	out, stderr, exit, err := r.output(ctx, s.dir, s.env, []string{"login", "--status"})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if exit == 1 && bytes.Contains(stderr, []byte("Error: not signed in")) {
		return account.ErrLogin
	}
	if err != nil {
		return turn.ErrUnavailable
	}
	email, prefix := strings.CutPrefix(strings.TrimSpace(string(out)), "Signed in as ")
	email, suffix := strings.CutSuffix(email, " (Google OAuth).")
	if !prefix || !suffix || !strings.Contains(email, "@") || strings.ContainsAny(email, " \r\n\t") {
		return turn.ErrUnavailable
	}
	if !strings.EqualFold(email, r.Account) {
		return account.ErrMismatch
	}
	after, err := os.Lstat(r.agyLoginFile())
	if err != nil || !sameAgyLogin(before, after) {
		return turn.ErrUnavailable
	}
	return nil
}

func sameAgyLogin(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

// The caller holds the slot mutex. Probe the locked private home with the
// usual independent CLI commands. Neither refresh nor preemption grants the
// idle process more time. A foreground turn always verifies login again.
func (r Runner) probeAgyProcess(ctx context.Context, p *agyProcess, models []string, publish func(account.Snapshot)) (account.Snapshot, error) {
	a, err := r.agyProbe(ctx, p.session, models, publish)
	preempted := ctx.Err() == context.Canceled && err == context.Canceled
	if !p.current(r) || !slices.Contains(models, p.model) ||
		(!preempted && (err != nil || !a.CanDispatchModel(r.Provider, p.model))) {
		r.slot.discard()
	}
	return a, err
}

func (r Runner) agyProbe(ctx context.Context, s session, models []string, publish func(account.Snapshot)) (account.Snapshot, error) {
	// Leave time within the monitor deadline to invalidate an old listing
	// on a catalog timeout. A foreground cancellation preserves the last probe.
	catalogCtx, cancelCatalog := context.WithTimeout(ctx, 8*time.Second)
	defer cancelCatalog()
	if err := r.agyIdentity(catalogCtx, s); err != nil {
		if catalogCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.Unconfirmed}, nil
		}
		return account.Snapshot{}, err
	}
	out, _, _, err := r.output(catalogCtx, s.dir, s.env, []string{"models"})
	if ctx.Err() != nil {
		return account.Snapshot{}, ctx.Err()
	}
	a := account.Snapshot{CheckedAt: time.Now().Unix(), Login: account.Verified}
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return a, nil
	}
	found := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, _, ok := strings.Cut(line, "\t")
		if !ok || !validModel(id) {
			return a, nil
		}
		found[id] = strings.HasPrefix(id, "gemini-")
	}
	a.SetListings(models, found)
	if !a.CanDispatch(r.Provider) {
		return a, nil
	}
	if publish != nil {
		publish(a)
	}
	usageCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if data, _, _, err := r.output(usageCtx, s.dir, s.env, []string{"usage", "--json"}); err == nil {
		applyAgyQuota(&a, data)
	}
	return a, nil
}

type agyBucket struct {
	ID, Window string
	Remaining  *float64 `json:"remaining_fraction"`
	Reset      string   `json:"reset_time"`
}

func applyAgyQuota(a *account.Snapshot, data []byte) {
	var report struct {
		Status  string
		Command struct {
			Name string
			Data struct {
				Groups []struct{ Buckets []agyBucket }
			}
		}
	}
	if json.Unmarshal(data, &report) != nil || report.Status != "SUCCESS" || report.Command.Name != "usage" {
		return
	}
	var weekly *agyBucket
	for _, g := range report.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.ID == "gemini-weekly" && b.Window == "weekly" {
				if weekly != nil {
					return
				}
				weekly = &b
			}
		}
	}
	if weekly == nil || weekly.Remaining == nil || *weekly.Remaining < 0 || *weekly.Remaining > 1 {
		return
	}
	var reset int64
	if weekly.Reset != "" {
		t, err := time.Parse(time.RFC3339, weekly.Reset)
		if err != nil || t.Unix() <= a.CheckedAt {
			return
		}
		reset = t.Unix()
	}
	allowed := *weekly.Remaining > 0
	used := int(math.Round((1 - *weekly.Remaining) * 100))
	if allowed {
		used = min(used, 99)
	}
	a.Primary = &account.Window{Used: &used, Minutes: 7 * 24 * 60, Reset: reset, ObservedAt: a.CheckedAt}
	a.Allowed = &allowed
	a.Limited = !allowed
}
