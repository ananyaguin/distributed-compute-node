// Package presets turns common kinds of work into jobs: Blender renders, ffmpeg transcodes,
// script sweeps and OCR.
package presets

import (
	"errors"
	"fmt"
	"strings"

	"dcn/internal/api"
)

type Options struct {
	Input string // render: the .blend file's name; sweep: the script's name (sent with the job)
	GPU   bool
	Lang  string // ocr: tesseract languages, e.g. eng+hin
	Args  string // video: ffmpeg output arguments replacing the default codec settings
}

var Names = []string{"render", "video", "sweep", "ocr"}

// Apply fills in sp's command, needs and merge step for a preset.
func Apply(name string, o Options, sp *api.JobSpec) error {
	tool := ""
	switch name {
	case "render":
		if o.Input == "" {
			return errors.New("render needs a .blend file: swarm render scene.blend --frames 1-250")
		}
		tool = "blender"
		sp.Argv = []string{"blender", "-b", "{dir}/" + o.Input, "-o", "{out}/frame_#####", "-F", "PNG", "-s", "{first}", "-e", "{last}", "-a"}
		if o.GPU {
			sp.Argv = append(sp.Argv, "--", "--cycles-device", "CUDA")
		}
	case "video":
		tool = "ffmpeg"
		codec := "-c:v libx264 -preset medium -crf 23 -c:a aac"
		if o.GPU {
			codec = "-c:v h264_nvenc -preset p5 -cq 23 -c:a aac"
		}
		if o.Args != "" {
			codec = o.Args
		}
		sp.Argv = append([]string{"ffmpeg", "-hide_banner", "-nostdin", "-y", "-i", "{file}"}, strings.Fields(codec)...)
		sp.Argv = append(sp.Argv, "{out}/{name}.mp4")
	case "sweep":
		if o.Input == "" {
			return errors.New("sweep needs a script: swarm sweep train.py --values 0.1,0.01")
		}
		tool = "python3"
		sp.Argv = []string{"python3", "{dir}/" + o.Input, "{item}", "{out}"}
	case "ocr":
		tool = "tesseract"
		lang := o.Lang
		if lang == "" {
			lang = "eng"
		}
		sp.Argv = []string{"tesseract", "{file}", "{out}/{name}", "-l", lang}
		sp.Merge = "text"
	default:
		return fmt.Errorf("unknown preset %q (have: %s)", name, strings.Join(Names, ", "))
	}
	sp.Preset = name
	sp.Needs.GPU = sp.Needs.GPU || o.GPU
	sp.Needs.Tools = append(sp.Needs.Tools, tool)
	if sp.Name == "" {
		sp.Name = name
	}
	return nil
}
