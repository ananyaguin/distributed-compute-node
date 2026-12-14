package node

import "testing"

func TestOwnerLoadLeavesOutSwarmTasks(t *testing.T) {
	for _, c := range []struct{ cpu, cores, tasks, want int }{
		{10, 8, 0, 10},  // the owner's own use
		{50, 8, 4, 0},   // four swarm tasks fill half of 8 cores
		{90, 8, 4, 40},  // the rest is the owner
		{100, 8, 12, 0}, // more tasks than cores: never below zero
		{-1, 8, 0, 0},   // CPU use unknown
	} {
		if got := ownerLoad(c.cpu, c.cores, c.tasks); got != c.want {
			t.Errorf("ownerLoad(%d, %d, %d) = %d, want %d", c.cpu, c.cores, c.tasks, got, c.want)
		}
	}
}
