# 3. Scheduling: rules first, learning second

Principle: learning only ranks choices that the rules already allow. Hard constraints (capabilities,
caps, the user being active, battery) are never a model's decision. Every learned policy has a rule
baseline it must beat on recorded traces before it is switched on, and falls back to that baseline
when its own error grows (ComputeLink does this today: AI scheduling falls back above 50% error).

All models live on the hub, have a few dozen parameters, update in microseconds per finished task,
and need no ML framework or GPU. Nodes run no models.

## 3.1 Phase 1: deterministic baseline

**Admission (on the node, by the governor).** Free slots = min(threads allowed by the current cap,
memory cap / task memory estimate, disk free / task disk estimate), zero when paused, on battery or
under pressure. The node only asks for work when it has a slot; the hub never pushes.

**Eligibility (on the hub).** A task may go to a node only if the node has the runner, the OS and
architecture the tool version exists for, enough RAM for the task's estimate, the GPU class the job
was pinned to (if any), and has not already failed this task.

**Order.** Jobs share the cluster fairly: round-robin between submitters, then between their jobs,
so one 10,000-page OCR job cannot starve a 20-frame render. Within a job, largest tasks first
(longest processing time first), which shortens the tail.

**Placement.** When a node asks, give it the eligible task with the best score:

```
score = cost estimate x speed rank bonus   (big tasks to fast nodes, small to slow: ComputeLink's speed rule)
      + locality bonus                     (node already holds the task's input blobs)
      - expected transfer time             (bytes missing / node's measured bandwidth)
```

**Cost estimate per task**, in seconds on a reference machine, from runner features:

| Runner | Features | First guess |
|---|---|---|
| Blender | width x height x samples x frames, scene file size, device class | node benchmark (a tiny standard scene) x pixel-samples ratio |
| ffmpeg | duration x width x height x frame rate, codec, preset, CRF | benchmark (2 s reference clip) x pixel-seconds ratio |
| OCR | page JPEG bytes (text density shows in file size more than pixel count, as measured for ComputeLink) | benchmark page x bytes ratio |

**Stragglers.** When a job has no queued tasks left and a running task is 1.5x past its estimate,
start a backup copy on the fastest idle node; the first valid result wins, the other is cancelled
(MapReduce backup tasks; LATE-style choice of which task to copy).

**Leases.** 30 s, renewed every 3 s; a node that drops out loses its tasks after the grace period.

This baseline alone gives a working, fair, failure-tolerant farm, and is what phase 1 ships.

## 3.2 Phase 2: learned policies

### Runtime prediction (the core model)

Per runner, one regression over every finished task:

```
ln(seconds) ~ w . [1, ln(cost features...), ln(node benchmark), threads used / cores, node on battery?, user active?]
```

- Ridge regression with a prior centred on "runtime is proportional to cost / benchmark speed", so
  it is sensible from the first task and only learns corrections (ComputeLink's predictor, extended
  with more features).
- Per-node residuals (an exponentially weighted mean of the last 10) capture what features miss: a
  laptop that throttles, a PC with slow disks.
- Quantiles from the residual spread give P50 and P90, not just one number. The scheduler plans with
  P50 and judges stragglers with P90.

### Placement by earliest predicted finish

With predictions, placement becomes a small optimisation: give the asking node the task that keeps
the job's predicted finish time lowest. Long tasks go to nodes predicted to finish them before
everyone else runs out of work (ComputeLink's AI pick), and a slow node is given a short task near
the end rather than the last big one. This is a greedy form of HEFT (heterogeneous earliest finish
time), cheap enough to run on every request.

### Availability prediction (the lab-specific win)

Lab and office machines follow a weekly rhythm: idle at night, busy at 9 am, offline on Sundays.
For each node, a logistic model over hour-of-week (168 buckets, smoothed) predicts the chance the
node stays idle for the next T minutes. A 20-minute render is not started on a PC that is usually
claimed by a student in 5 minutes. This needs only counts per bucket, updated once a minute.

### Straggler and anomaly detection

- A running task past its P90 triggers a backup copy (replaces the fixed 1.5x rule).
- A node whose residuals drift upward for many tasks (CUSUM on residuals) is flagged: usually heat,
  a failing disk or a background update. The dashboard says "Lab-PC-07 is running 2.1x slower than
  usual since 14:00" and the scheduler lowers its share.
- A node whose results fail or time out more than others is moved behind healthier nodes.

### Tuning task size (optional, phase 3)

How many frames or pages per task is a trade-off between overhead and tail length. A small
Thompson-sampling bandit per runner tries a few sizes (1, 2, 4, 8 frames) and keeps the one with the
best measured throughput. Off by default; on only once the simulator shows a gain.

## 3.3 Measuring that learning helps

The hub records every task's features, node, start, finish and outcome. A **discrete-event
simulator** (in `test/sim`) replays those traces against any policy, so policies are compared on the
same workload without real machines:

| Metric | Why |
|---|---|
| Job makespan (submit to last result) | what the user feels |
| P95 task slowdown vs. the task's own runtime | fairness and tail |
| Prediction error (MAPE, and P90 coverage: does 90% of tasks finish under P90?) | model health |
| Foreground impact (benchmark slowdown on nodes while sharing) | politeness |
| Wasted work (backup copies and lost leases, in compute seconds) | cost of speculation |

A learned policy is enabled only when it beats the baseline on makespan by a margin (target 10%)
on recorded traces without worse foreground impact. For a college report, these tables are the
evaluation chapter.

## 3.4 Guardrails

- Hard constraints are checked after the model chooses, and a violating choice is discarded.
- Fallback to the phase 1 rules when MAPE over the last 20 tasks exceeds 50%, or with fewer than 8
  finished tasks for a runner (ComputeLink's thresholds, a sensible start).
- Every scheduling decision is logged with its predicted and actual time, so the dashboard can show
  why a task went where it did.
