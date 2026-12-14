// Package api holds the JSON messages shared by the hub, nodes, the CLI and the dashboard.
package api

import "time"

type GPU struct {
	Name   string `json:"name"`
	VRAMMB int    `json:"vramMB,omitempty"`
	Vendor string `json:"vendor,omitempty"`
}

// NodeInfo is what a machine reports about itself on every poll.
type NodeInfo struct {
	Name      string            `json:"name"`
	OS        string            `json:"os"`
	Arch      string            `json:"arch"`
	Version   string            `json:"version,omitempty"`
	Cores     int               `json:"cores"`
	CPUShare  int               `json:"cpuShare"` // percent of cores offered to jobs
	MemMB     int               `json:"memMB"`
	FreeMemMB int               `json:"freeMemMB"`
	GPUs      []GPU             `json:"gpus,omitempty"`
	Tools     map[string]string `json:"tools,omitempty"` // tool name -> version line
	OnBattery bool              `json:"onBattery,omitempty"`
	CPUPct    int               `json:"cpuPct"`             // whole machine's CPU in use now, -1 if unknown
	OwnerPct  int               `json:"ownerPct"`           // of that, what the owner's own programs use
	Apps      []string          `json:"apps,omitempty"`     // apps this machine can run for others
	Display   string            `json:"display,omitempty"`  // how it shows them: xpra, rdp or vnc
	Addrs     []string          `json:"addrs,omitempty"`    // host:port of its tunnel for direct links
	TunnelFP  string            `json:"tunnelFP,omitempty"` // its tunnel certificate's fingerprint
}

// Needs is what one task of a job requires from a machine.
type Needs struct {
	Tools []string `json:"tools,omitempty"`
	CPUs  int      `json:"cpus,omitempty"`
	MemMB int      `json:"memMB,omitempty"`
	GPU   bool     `json:"gpu,omitempty"`
	Net   bool     `json:"net,omitempty"`
}

// File is a content-addressed file: Name is a plain base name, SHA its SHA-256 in hex.
type File struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
}

// Item is one piece of a job: a value, input files, or both.
type Item struct {
	ID    string `json:"id"`
	Value string `json:"value,omitempty"`
	Files []File `json:"files,omitempty"`
}

// JobSpec is what a user submits. Argv may contain the placeholders {item} {file} {name} {out} {dir}.
type JobSpec struct {
	Name       string   `json:"name"`
	Preset     string   `json:"preset,omitempty"`
	Argv       []string `json:"argv"`
	Shell      bool     `json:"shell,omitempty"`
	Needs      Needs    `json:"needs"`
	Shared     []File   `json:"shared,omitempty"` // copied into every task's folder
	Items      []Item   `json:"items"`
	TimeoutSec int      `json:"timeoutSec,omitempty"`
	Verify     bool     `json:"verify,omitempty"`
	Merge      string   `json:"merge,omitempty"` // client-side merge step, e.g. "text" for OCR
}

// Assignment is one task given to one node.
type Assignment struct {
	TaskID     string   `json:"taskId"`
	JobID      string   `json:"jobId"`
	Attempt    int      `json:"attempt"`
	Argv       []string `json:"argv"`
	Shell      bool     `json:"shell,omitempty"`
	Needs      Needs    `json:"needs"`
	Item       Item     `json:"item"`
	Shared     []File   `json:"shared,omitempty"`
	TimeoutSec int      `json:"timeoutSec,omitempty"`
}

type Running struct {
	TaskID  string `json:"taskId"`
	Attempt int    `json:"attempt"`
}

// Result is a node's report for one assignment.
type Result struct {
	TaskID    string `json:"taskId"`
	Attempt   int    `json:"attempt"`
	ExitCode  int    `json:"exitCode"`
	Error     string `json:"error,omitempty"`
	Outputs   []File `json:"outputs,omitempty"`
	Log       string `json:"log,omitempty"`
	ElapsedMs int64  `json:"elapsedMs"`
}

func (r Result) OK() bool { return r.ExitCode == 0 && r.Error == "" }

type JoinRequest struct {
	Invite string   `json:"invite"`
	Info   NodeInfo `json:"info"`
}

type JoinResponse struct {
	NodeID string `json:"nodeId"`
	Token  string `json:"token"`
	HubID  string `json:"hubId"`
}

type PollRequest struct {
	Info     NodeInfo        `json:"info"`
	Running  []Running       `json:"running"`
	Sessions []SessionStatus `json:"sessions,omitempty"`
	Paused   bool            `json:"paused,omitempty"` // paused on the machine itself (battery, local switch)
}

type PollResponse struct {
	Sessions []SessionStart `json:"sessions,omitempty"` // apps to start
	End      []string       `json:"end,omitempty"`      // sessions to close
	Relays   []Relay        `json:"relays,omitempty"`   // viewers waiting at the hub's relay
	Tasks    []Assignment   `json:"tasks,omitempty"`
	Abort    []string       `json:"abort,omitempty"`  // task IDs the node must stop
	Paused   bool           `json:"paused,omitempty"` // paused from the dashboard
}

// Views for the dashboard and CLI.

type Try struct {
	Node     string    `json:"node"`
	Attempt  int       `json:"attempt"`
	ExitCode int       `json:"exitCode"`
	Error    string    `json:"error,omitempty"`
	Log      string    `json:"log,omitempty"`
	At       time.Time `json:"at"`
}

type TaskView struct {
	ID      string  `json:"id"`
	Index   int     `json:"index"`
	Item    Item    `json:"item"`
	State   string  `json:"state"`
	Attempt int     `json:"attempt"`
	Node    string  `json:"node,omitempty"`
	NodeID  string  `json:"nodeID,omitempty"`
	Result  *Result `json:"result,omitempty"`
	Copies  int     `json:"copies,omitempty"`
	Tries   []Try   `json:"tries,omitempty"`
}

type JobView struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Preset  string         `json:"preset,omitempty"`
	Status  string         `json:"status"`
	By      string         `json:"by"`
	Created time.Time      `json:"created"`
	Ended   *time.Time     `json:"ended,omitempty"`
	Total   int            `json:"total"`
	Counts  map[string]int `json:"counts"`
	Spec    JobSpec        `json:"spec"`
	Tasks   []TaskView     `json:"tasks,omitempty"`
	CPUMs   int64          `json:"cpuMs"`  // time its finished tasks ran, added up
	WallMs  int64          `json:"wallMs"` // time since it was submitted (until it ended)
	EtaSec  int            `json:"etaSec"` // predicted seconds left, 0 if unknown or ended
	Slow    []Straggler    `json:"slow,omitempty"`
}

// Straggler is a running task that takes far longer than the job's tasks usually do: its machine
// may be overheating, swapping or busy with its owner's work.
type Straggler struct {
	Item  string  `json:"item"`
	Node  string  `json:"node"`
	Sec   int     `json:"sec"`
	Times float64 `json:"times"` // how many times the usual task time
}

type NodeView struct {
	ID       string    `json:"id"`
	Info     NodeInfo  `json:"info"`
	State    string    `json:"state"` // online, offline, paused, quarantined
	Running  int       `json:"running"`
	Done     int       `json:"done"`
	Strikes  int       `json:"strikes,omitempty"`
	LastSeen time.Time `json:"lastSeen"`
	Speed    float64   `json:"speed,omitempty"` // learned: how fast it runs tasks against the others (1 = average)
	Guest    bool      `json:"guest,omitempty"` // a phone's browser that joined from the QR code
}

// Remote apps ("sessions"): an app runs on another machine and its window shows here.

type SessionRequest struct {
	App string `json:"app"`
	On  string `json:"on,omitempty"` // machine name; empty = the best idle machine
}

type SessionStart struct {
	ID    string `json:"id"`
	App   string `json:"app"`
	Token string `json:"token"`
}

// SessionStatus is a node's report on a session it runs.
type SessionStatus struct {
	ID      string `json:"id"`
	State   string `json:"state"` // running, ended
	Display string `json:"display,omitempty"`
	Program string `json:"program,omitempty"` // RDP RemoteApp: the program's path on the worker
	Error   string `json:"error,omitempty"`
}

type Relay struct {
	Session string `json:"session"`
	Conn    string `json:"conn"`
}

type SessionView struct {
	ID          string    `json:"id"`
	App         string    `json:"app"`
	By          string    `json:"by"`
	Node        string    `json:"node"` // machine name
	NodeID      string    `json:"nodeId"`
	State       string    `json:"state"` // starting, running, ending, ended
	Display     string    `json:"display,omitempty"`
	Program     string    `json:"program,omitempty"`
	Error       string    `json:"error,omitempty"`
	Addrs       []string  `json:"addrs,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Token       string    `json:"token,omitempty"`
	Created     time.Time `json:"created"`
}
