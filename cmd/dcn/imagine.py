# One task of `swarm imagine`: paint images for a range of seeds with SD-Turbo.
# argv: prompt first-last out model-folder
import os, sys

prompt, seeds, out, model = sys.argv[1:5]
first, last = (int(x) for x in seeds.split("-"))
os.makedirs(out, exist_ok=True)

import torch
from diffusers import AutoPipelineForText2Image

if torch.cuda.is_available():
    dev, dtype = "cuda", torch.float16
elif getattr(torch.backends, "mps", None) and torch.backends.mps.is_available():
    dev, dtype = "mps", torch.float16
else:
    dev, dtype = "cpu", torch.float32
    torch.set_num_threads(max(1, int(os.environ.get("SWARM_CPUS", "4"))))

lock = None
if dev == "cuda" and os.path.isdir("/dev/shm"):  # one task at a time on this machine's GPU
    import fcntl
    lock = open("/dev/shm/swarm-imagegen.lock", "w")
    fcntl.flock(lock, fcntl.LOCK_EX)

pipe = AutoPipelineForText2Image.from_pretrained(model, torch_dtype=dtype).to(dev)
pipe.set_progress_bar_config(disable=True)
for seed in range(first, last + 1):
    g = torch.Generator("cpu").manual_seed(seed)
    img = pipe(prompt, num_inference_steps=1, guidance_scale=0.0, width=512, height=512, generator=g).images[0]
    img.save(os.path.join(out, "img-%04d.png" % seed))
    print("seed %d done on %s" % (seed, dev), flush=True)

# free the GPU before the next task gets the lock: at exit Python would drop the lock first
del pipe
if dev == "cuda":
    torch.cuda.empty_cache()
if lock:
    lock.close()
