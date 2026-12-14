package main

import (
	"testing"

	"dcn/internal/api"
)

func TestLiveCountsThisMachinesTasks(t *testing.T) {
	l := newLive(access{URLs: []string{"https://127.0.0.1:1"}})
	l.peers.at = l.peers.at.AddDate(100, 0, 0) // no hub to ask
	a := api.Assignment{TaskID: "t1", JobID: "j1", Item: api.Item{ID: "7"}}
	l.task(a, nil)
	if v := l.view(); len(v.Running) != 1 || v.Running[0].Item != "7" {
		t.Fatalf("running %+v", v.Running)
	}
	l.task(a, &api.Result{ElapsedMs: 2500})
	l.task(api.Assignment{TaskID: "t2"}, &api.Result{ExitCode: 1})
	if v := l.view(); len(v.Running) != 0 || v.Done != 1 || v.Failed != 1 || v.BusySec != 2 {
		t.Fatalf("after finishing: %+v", v)
	}
}
