// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"fmt"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

func TestStandOf(t *testing.T) {
	const (
		needs     = movesv1.MoveStand_MOVE_STAND_NEEDS_SOMEBODY
		coming    = movesv1.MoveStand_MOVE_STAND_COMING
		here      = movesv1.MoveStand_MOVE_STAND_HERE
		ready     = movesv1.MoveStand_MOVE_STAND_READY
		switching = movesv1.MoveStand_MOVE_STAND_SWITCHING
		live      = movesv1.MoveStand_MOVE_STAND_LIVE
	)
	compared := func(word movesv1.ComparisonWord) *movesv1.Comparison {
		return &movesv1.Comparison{State: movesv1.ComparisonState_COMPARISON_STATE_COMPARED, Word: word}
	}
	same, worse := compared(movesv1.ComparisonWord_COMPARISON_WORD_SAME), compared(movesv1.ComparisonWord_COMPARISON_WORD_WORSE)
	accepted := proto.CloneOf(worse)
	accepted.AcceptedAt = timestamppb.Now()
	anew := proto.CloneOf(same)
	anew.State = movesv1.ComparisonState_COMPARISON_STATE_COMPARING
	wants := func(job movesv1.SwitchJob, state movesv1.SwitchState) *movesv1.Switch {
		return &movesv1.Switch{Job: job, State: state}
	}
	moved, isLive := movesv1.MoveState_MOVE_STATE_MOVED, movesv1.MoveState_MOVE_STATE_LIVE
	for _, tt := range []struct {
		what string
		m    *movesv1.Move
		want movesv1.MoveStand
	}{
		{"one in the queue", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_WAITING}, coming},
		{"one that is fetched", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_MOVING}, coming},
		{"one that asks", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_LOOKED}, needs},
		{"one that cannot be taken", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_UNUSABLE}, needs},
		{"one that broke off", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_FAILED, Comparison: same}, needs},
		{"one that was given up", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_GIVEN_UP, Comparison: worse}, movesv1.MoveStand_MOVE_STAND_UNSPECIFIED},
		{"one that is here", &movesv1.Move{State: moved}, here},
		{"and being compared anew", &movesv1.Move{State: moved, Comparison: anew}, here},
		{"and could not be compared", &movesv1.Move{State: moved, Comparison: &movesv1.Comparison{State: movesv1.ComparisonState_COMPARISON_STATE_FAILED}}, here},
		{"and is the same", &movesv1.Move{State: moved, Comparison: same}, ready},
		{"and is different, as news are", &movesv1.Move{State: moved, Comparison: compared(movesv1.ComparisonWord_COMPARISON_WORD_DIFFERENT)}, ready},
		{"and is worse", &movesv1.Move{State: moved, Comparison: worse}, needs},
		{"and is good enough", &movesv1.Move{State: moved, Comparison: accepted}, ready},
		{"one that gets what has changed", &movesv1.Move{State: movesv1.MoveState_MOVE_STATE_MOVING, Again: true, Comparison: same}, ready},
		{"one whose records are read", &movesv1.Move{State: moved, Comparison: same, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_READ, movesv1.SwitchState_SWITCH_STATE_RUNNING)}, ready},
		{"one whose records could not be read", &movesv1.Move{State: moved, Comparison: same, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_READY, movesv1.SwitchState_SWITCH_STATE_FAILED)}, ready},
		{"one that waits for its time", &movesv1.Move{State: moved, Comparison: same, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_SWITCH, movesv1.SwitchState_SWITCH_STATE_WAITING)}, switching},
		{"one whose switch did not work", &movesv1.Move{State: moved, Comparison: same, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_SWITCH, movesv1.SwitchState_SWITCH_STATE_FAILED)}, needs},
		{"one that is live", &movesv1.Move{State: isLive, Comparison: worse, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_SWITCH, movesv1.SwitchState_SWITCH_STATE_DONE)}, live},
		{"and not led on", &movesv1.Move{State: isLive, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_LEAD, movesv1.SwitchState_SWITCH_STATE_FAILED)}, needs},
		{"and goes back", &movesv1.Move{State: isLive, Switch: wants(movesv1.SwitchJob_SWITCH_JOB_BACK, movesv1.SwitchState_SWITCH_STATE_RUNNING)}, switching},
	} {
		if got := standOf(tt.m); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.what, got, tt.want)
		}
	}
}

// The list of old servers counts what the page of one shows, whatever is known of each account.
func TestStandsAreCounted(t *testing.T) {
	var people []cpmovetest.Account
	var names []string
	for i := range 12 {
		n := fmt.Sprintf("user%d", i)
		people, names = append(people, person(n, n+".example")), append(names, n)
	}
	b, s, id := newOldBed(t, people...)
	b.confirmed(s, id)
	b.exec(`UPDATE old_servers SET at_once = 5`)
	for few := range slices.Chunk(names[:11], 5) {
		b.here(s, id, few...)
	}
	set := func(name, sql string, args ...any) {
		b.exec(sql, append([]any{name}, args...)...)
	}
	compare := func(name, state, word string, accepted bool) {
		set(name, `INSERT INTO move_comparisons (move_id, state, word, created_at, accepted_at) SELECT id, $2, $3, now(), CASE WHEN $4 THEN now() END FROM moves WHERE old_user = $1
			ON CONFLICT (move_id) DO UPDATE SET state = excluded.state, word = excluded.word, accepted_at = excluded.accepted_at`, state, word, accepted)
	}
	change := func(name, job, state string) {
		set(name, `INSERT INTO switches (move_id, old_server_id, job, state, wanted_at) SELECT id, old_server_id, $2, $3, now() FROM moves WHERE old_user = $1
			ON CONFLICT (move_id) DO UPDATE SET job = excluded.job, state = excluded.state`, job, state)
	}
	compare("user0", "compared", "same", false)
	compare("user1", "compared", "worse", false)
	compare("user2", "compared", "worse", true)
	compare("user3", "comparing", "worse", false)
	compare("user4", "compared", "different", false)
	change("user4", "switch", "waiting")
	compare("user5", "compared", "same", false)
	change("user5", "switch", "failed")
	set("user6", `UPDATE moves SET state = 'live' WHERE old_user = $1`)
	set("user7", `UPDATE moves SET state = 'failed' WHERE old_user = $1`)
	set("user8", `UPDATE moves SET state = 'looked', by_itself = true WHERE old_user = $1`)
	set("user9", `UPDATE moves SET state = 'looked', by_itself = false WHERE old_user = $1`)
	set("user10", `UPDATE moves SET state = 'given_up' WHERE old_user = $1`)

	res, err := s.GetOldServer(b.owner, &movesv1.GetOldServerRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	want := map[movesv1.MoveStand]uint32{}
	for _, a := range res.GetAccounts() {
		if m := a.GetMove(); m != nil {
			want[m.GetStand()]++
			if m.GetStand() == movesv1.MoveStand_MOVE_STAND_UNSPECIFIED {
				t.Errorf("%s stands nowhere: %v", a.GetUser(), m)
			}
		}
	}
	if want[movesv1.MoveStand_MOVE_STAND_NEEDS_SOMEBODY] != 4 || want[movesv1.MoveStand_MOVE_STAND_READY] != 2 || want[movesv1.MoveStand_MOVE_STAND_LIVE] != 1 {
		t.Errorf("the accounts stand like this: %v", want)
	}
	list, err := s.ListOldServers(b.owner, &movesv1.ListOldServersRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[movesv1.MoveStand]uint32{}
	for _, c := range list.GetServers()[0].GetStands() {
		got[c.GetStand()] = c.GetAccounts()
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the list counts %v, and the page shows %v", got, want)
	}
}
