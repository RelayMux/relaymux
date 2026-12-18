package domain

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Workflow is the immutable, reviewed API graph, never a client-supplied graph.
type Workflow struct {
	Checkpoints map[string]string       `json:"checkpoints,omitempty"`
	Graph       map[string]GraphNode    `json:"graph"`
	Fields      map[string]InputMapping `json:"fields"`
	Output      string                  `json:"output"`
}
type GraphNode struct {
	Class  string         `json:"class_type"`
	Inputs map[string]any `json:"inputs"`
	Meta   map[string]any `json:"_meta,omitempty"`
}
type InputMapping struct {
	Node    string  `json:"node"`
	Param   string  `json:"param"`
	Type    string  `json:"type"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Default any     `json:"default,omitempty"`
}

const SDXLCheckpoint = "sd_xl_turbo_1.0_fp16.safetensors"

type nodeContract struct {
	inputs  map[string]string
	outputs []string
}

var nodeContracts = map[string]nodeContract{
	"CheckpointLoaderSimple": {map[string]string{"ckpt_name": "weight"}, []string{"MODEL", "CLIP", "VAE"}},
	"CLIPTextEncode":         {map[string]string{"text": "text", "clip": "CLIP"}, []string{"CONDITIONING"}},
	"EmptyLatentImage":       {map[string]string{"width": "dimension", "height": "dimension", "batch_size": "single"}, []string{"LATENT"}},
	"KSampler":               {map[string]string{"model": "MODEL", "positive": "CONDITIONING", "negative": "CONDITIONING", "latent_image": "LATENT", "seed": "seed", "steps": "steps", "cfg": "cfg", "sampler_name": "sampler", "scheduler": "scheduler", "denoise": "strength"}, []string{"LATENT"}},
	"VAEDecode":              {map[string]string{"samples": "LATENT", "vae": "VAE"}, []string{"IMAGE"}},
	"ImageScale":             {map[string]string{"image": "IMAGE", "upscale_method": "method", "width": "dimension", "height": "dimension", "crop": "crop"}, []string{"IMAGE"}},
	"SaveImage":              {map[string]string{"images": "IMAGE", "filename_prefix": "prefix"}, nil},
}

func TrustedNodes(version string) map[string]string {
	out := map[string]string{}
	for name := range nodeContracts {
		out[name] = version
	}
	return out
}

type fieldLimit struct {
	kind     string
	min, max float64
}

var limits = map[string]fieldLimit{
	"text": {"string", 0, 2048}, "seed": {"integer", 0, 9007199254740991}, "steps": {"integer", 1, 50}, "dimension": {"integer", 256, 1024}, "cfg": {"number", 0, 20}, "strength": {"number", 0, 1},
}
var choices = map[string][]string{
	"sampler": {"euler", "euler_ancestral", "dpmpp_2m"}, "scheduler": {"normal", "karras", "simple"}, "prefix": {"relaymux_out", "ComfyUI"}, "method": {"bilinear", "bicubic", "lanczos", "nearest-exact"}, "crop": {"disabled", "center"},
}
var nodeID = regexp.MustCompile(`^[0-9]{1,9}$`)
var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,48}$`)

func invalidGraph(s string) error { return fmt.Errorf("%w: workflow %s", ErrInvalidConfig, s) }

func validValue(kind, param string, minV, maxV float64, v any) bool {
	if kind == "string" {
		s, ok := v.(string)
		size := float64(utf8.RuneCountInString(s))
		return ok && size >= minV && size <= maxV && !strings.Contains(s, "://") && !strings.ContainsRune(s, 0)
	}
	n, ok := v.(float64)
	return ok && n >= minV && n <= maxV && (kind == "number" || math.Trunc(n) == n) && (param != "dimension" || int(n)%8 == 0)
}

func (w Workflow) Validate() error {
	if len(w.Graph) > 64 || len(w.Fields) == 0 || len(w.Fields) > 32 || w.Graph[w.Output].Class != "SaveImage" {
		return invalidGraph("size or output node")
	}
	seen := map[string]uint8{}
	var visit func(string) error
	visit = func(id string) error {
		if seen[id] == 1 {
			return invalidGraph("cycle at " + id)
		}
		if seen[id] == 2 {
			return nil
		}
		seen[id] = 1
		n := w.Graph[id]
		spec, ok := nodeContracts[n.Class]
		if !ok || !nodeID.MatchString(id) || len(n.Inputs) != len(spec.inputs) {
			return invalidGraph("untrusted node or inputs at " + id)
		}
		for key, kind := range spec.inputs {
			v := n.Inputs[key]
			bad := invalidGraph(id + "." + key)
			if kind == "weight" {
				filename, ok := v.(string)
				if !ok || !computeName.MatchString(filename) || !strings.HasSuffix(filename, ".safetensors") || !digestHex.MatchString(w.Checkpoints[filename]) {
					return invalidGraph("missing reviewed checkpoint at " + id)
				}
			} else if l, ok := limits[kind]; ok {
				if !validValue(l.kind, kind, l.min, l.max, v) {
					return bad
				}
			} else if set, ok := choices[kind]; ok {
				s, ok := v.(string)
				if !ok || !slices.Contains(set, s) {
					return bad
				}
			} else if kind == "single" {
				if v != float64(1) {
					return bad
				}
			} else {
				link, ok := v.([]any)
				if !ok || len(link) != 2 {
					return bad
				}
				from, _ := link[0].(string)
				index, ok := link[1].(float64)
				outputs := nodeContracts[w.Graph[from].Class].outputs
				if !ok || index < 0 || index >= float64(len(outputs)) || math.Trunc(index) != index || outputs[int(index)] != kind {
					return bad
				}
				if err := visit(from); err != nil {
					return err
				}
			}
		}
		seen[id] = 2
		return nil
	}
	if err := visit(w.Output); err != nil {
		return err
	}
	if len(seen) != len(w.Graph) {
		return invalidGraph("disconnected nodes")
	}
	bound := map[string]bool{}
	for k, f := range w.Fields {
		if !fieldName.MatchString(k) || slices.Contains([]string{"model", "graph", "workflow", "command", "exec", "code", "script", "resource", "webhook_url", "webhook_secret", "constructor", "prototype", "prompt_id", "async", "request_id"}, k) {
			return invalidGraph("reserved input")
		}
		dest := f.Node + "." + f.Param
		kind := nodeContracts[w.Graph[f.Node].Class].inputs[f.Param]
		l, ok := limits[kind]
		if !ok || bound[dest] || f.Type != l.kind || f.Min < l.min || f.Max > l.max || f.Max < f.Min || (f.Type != "number" && (math.Trunc(f.Min) != f.Min || math.Trunc(f.Max) != f.Max)) || (f.Default != nil && !validValue(f.Type, kind, f.Min, f.Max, f.Default)) {
			return invalidGraph("mapping " + k)
		}
		bound[dest] = true
	}
	return nil
}

func (w Workflow) CheckInputs(p map[string]any) error {
	for k := range p {
		if _, ok := w.Fields[k]; !ok && k != "model" {
			return invalidGraph("unpublished parameter")
		}
	}
	for k, f := range w.Fields {
		v, ok := p[k]
		if !ok {
			v = f.Default
		}
		if !validValue(f.Type, nodeContracts[w.Graph[f.Node].Class].inputs[f.Param], f.Min, f.Max, v) {
			return invalidGraph("invalid value for " + k)
		}
	}
	return nil
}
