package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"dcn/internal/api"
)

// The fractal demo: one picture cut into strips, each strip one task, so every machine in the
// swarm paints part of it. The dashboard shows the picture filling in as strips come back.

type fractal struct{ W, H, Strips, Iter, SS int }

// About 10 CPU-minutes of work: half a minute to a minute on two laptops.
var demoFractal = fractal{W: 3840, H: 2160, Strips: 120, Iter: 20000, SS: 16}

// rows returns the first row and the number of rows of strip s.
func (f fractal) rows(s int) (int, int) {
	return s * f.H / f.Strips, (s+1)*f.H/f.Strips - s*f.H/f.Strips
}

// strip renders strip s as RGB bytes, SS x SS samples per pixel.
func (f fractal) strip(s int) []byte {
	const cx, cy, span = -0.7435669, 0.1314023, 0.0022
	y0, n := f.rows(s)
	buf := make([]byte, 0, f.W*n*3)
	for y := y0; y < y0+n; y++ {
		for x := 0; x < f.W; x++ {
			var r, g, b float64
			for sy := 0; sy < f.SS; sy++ {
				ci := cy + ((float64(y)+float64(sy)/float64(f.SS))/float64(f.H)-0.5)*span*float64(f.H)/float64(f.W)
				for sx := 0; sx < f.SS; sx++ {
					cr := cx + ((float64(x)+float64(sx)/float64(f.SS))/float64(f.W)-0.5)*span
					zr, zi, k := 0.0, 0.0, 0
					for k < f.Iter && zr*zr+zi*zi < 4 {
						zr, zi = zr*zr-zi*zi+cr, 2*zr*zi+ci
						k++
					}
					cr2, cg, cb := f.color(k)
					r, g, b = r+cr2, g+cg, b+cb
				}
			}
			q := float64(f.SS * f.SS)
			buf = append(buf, byte(r/q), byte(g/q), byte(b/q))
		}
	}
	return buf
}

func (f fractal) color(k int) (float64, float64, float64) {
	if k == f.Iter {
		return 12, 12, 16
	}
	t := math.Log(float64(k+1)) / math.Log(float64(f.Iter+1)) // log scale: most points escape after a few hundred of the many iterations
	t = math.Min(1, math.Max(0, (t-0.32)/0.5))                // and stretch that band over the whole palette
	lerp := func(a, b [3]float64, u float64) (float64, float64, float64) {
		return a[0] + (b[0]-a[0])*u, a[1] + (b[1]-a[1])*u, a[2] + (b[2]-a[2])*u
	}
	dark, orange, cream := [3]float64{13, 13, 20}, [3]float64{255, 79, 26}, [3]float64{255, 236, 200}
	if t < 0.5 {
		return lerp(dark, orange, t*2)
	}
	return lerp(orange, cream, (t-0.5)*2)
}

// args are the task's command line for strip {item} (the hub fills in {swarm} and {out}).
func (f fractal) args() []string {
	return []string{"{swarm}", "compute", "fractal", "{item}", strconv.Itoa(f.Strips), strconv.Itoa(f.W), strconv.Itoa(f.H), strconv.Itoa(f.Iter), strconv.Itoa(f.SS), "{out}"}
}

// cmdCompute is what a task runs: swarm compute fractal <strip> <strips> <w> <h> <iter> <ss> <out>.
func cmdCompute(args []string) error {
	if len(args) > 0 && args[0] == "imagine" {
		return computeImagine(args[1:])
	}
	if len(args) != 8 || args[0] != "fractal" {
		return errors.New("usage: swarm compute fractal <strip> <strips> <width> <height> <iterations> <samples> <out folder>")
	}
	v := make([]int, 6)
	for i := range v {
		n, err := strconv.Atoi(args[i+1])
		if err != nil || n < 0 || n > 100000 {
			return fmt.Errorf("bad number %q", args[i+1])
		}
		v[i] = n
	}
	f := fractal{W: v[2], H: v[3], Strips: max(1, v[1]), Iter: max(1, v[4]), SS: max(1, v[5])}
	if v[0] >= f.Strips || f.W*f.H > 8000*8000 {
		return errors.New("strip or size out of range")
	}
	os.MkdirAll(args[7], 0o755)
	return os.WriteFile(filepath.Join(args[7], "strip.rgb"), f.strip(v[0]), 0o644)
}

// cmdDemo runs the fractal on the whole swarm and saves the picture.
func cmdDemo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	out := fs.String("out", "swarm-demo.png", "where to save the picture")
	quick := fs.Bool("quick", false, "16 times less work, for a quick check")
	fs.Parse(args)
	c, err := hubClient()
	if err != nil {
		return err
	}
	f := demoFractal
	if *quick {
		f.SS = 4
	}
	sp := api.JobSpec{Name: "fractal", Argv: f.args()}
	for i := range f.Strips {
		sp.Items = append(sp.Items, api.Item{ID: strconv.Itoa(i), Value: strconv.Itoa(i)})
	}
	id, err := c.Submit(sp)
	if err != nil {
		return err
	}
	fmt.Printf("job %s: a %dx%d picture in %d strips. Watch it fill in on the dashboard.\n", id, f.W, f.H, f.Strips)
	ctx, stop := signalContext()
	defer stop()
	start := time.Now()
	v, err := c.Wait(ctx, id, time.Second, func(v api.JobView) {
		fmt.Fprintf(os.Stderr, "\r%s  %s   ", progress(v), time.Since(start).Round(time.Second))
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "swarm-demo")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := c.Collect(v, dir); err != nil {
		return err
	}
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	for s := range f.Strips {
		b, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(s), "strip.rgb"))
		if err != nil {
			return fmt.Errorf("strip %d is missing: %w", s, err)
		}
		y0, _ := f.rows(s)
		for i := 0; i+2 < len(b); i += 3 {
			p := (y0*f.W + i/3) * 4
			copy(img.Pix[p:p+3], b[i:i+3])
			img.Pix[p+3] = 255
		}
	}
	w, err := os.Create(*out)
	if err != nil {
		return err
	}
	defer w.Close()
	if err := png.Encode(w, img); err != nil {
		return err
	}
	fmt.Printf("%s saved: %s of work done in %s, %.1fx faster than one core\n", *out, (time.Duration(v.CPUMs) * time.Millisecond).Round(time.Second), time.Since(start).Round(time.Second), float64(v.CPUMs)/float64(max(1, v.WallMs)))
	return nil
}
