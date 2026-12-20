package livecore

import (
	"math"
	"strconv"
	"strings"
)

// Class42 CL_QUALITY_FIELDS — the four per-source quality picks of
// cl_set_quality: teacherCamera, studentCamera, teacherScreen and
// studentScreen.
var qualityFields = [4]string{"teacherCamera", "studentCamera", "teacherScreen", "studentScreen"}

// cl_quality_options: the plugin default plus the video-presets levels.
var qualityLevelsValid = map[string]bool{"default": true, "low": true, "medium": true, "high": true}

// The preset levels alone (video-presets.json "levels") — what an admin
// default may name.
var presetLevels = map[string]bool{"low": true, "medium": true, "high": true}

type qualityPreset struct {
	sizes    []string
	defaults map[string][3]int // level → width, height, frameRate
}

// video-presets.json, verbatim.
var qualityPresets = map[string]qualityPreset{
	"camera": {
		sizes:    []string{"32x32", "64x64", "128x128", "256x256", "360x360", "480x480"},
		defaults: map[string][3]int{"low": {128, 128, 8}, "medium": {256, 256, 12}, "high": {480, 480, 18}},
	},
	"screen": {
		sizes:    []string{"320x180", "480x270", "640x360", "854x480", "960x540", "1280x720"},
		defaults: map[string][3]int{"low": {640, 360, 5}, "medium": {960, 540, 10}, "high": {1280, 720, 15}},
	},
}

const qualityFpsMin, qualityFpsMax = 5, 20

// VideoProfile is cl_video_profile's resolved output: capture size,
// frame rate and the encoder cap for one source at one level.
type VideoProfile struct {
	Width     int `json:"width"`
	Height    int `json:"height"`
	FrameRate int `json:"frameRate"`
	Bitrate   int `json:"bitrate"`
}

// validateLevels enforces cl_set_quality's shape rule: exactly the four
// fields, each carrying a known level — a partial, extra or unknown
// selection never reaches the room.
func validateLevels(levels map[string]string) error {
	if len(levels) != len(qualityFields) {
		return ErrInvalid
	}
	for _, field := range qualityFields {
		if !qualityLevelsValid[levels[field]] {
			return ErrInvalid
		}
	}
	return nil
}

// videoProfile mirrors cl_video_profile: the preset size and frame rate
// for the level, overridden by the admin's per-source keys
// (camera_low_size, screen_high_fps, …) when they are valid, capped by
// the same encoder budget.
func videoProfile(cfg map[string]string, kind, level string) VideoProfile {
	preset, ok := qualityPresets[kind]
	if !ok {
		return VideoProfile{}
	}
	def, ok := preset.defaults[level]
	if !ok {
		def = preset.defaults["low"]
	}
	width, height, fps := def[0], def[1], def[2]
	if chosen := cfg[kind+"_"+level+"_size"]; chosen != "" {
		for _, size := range preset.sizes {
			if size == chosen {
				if w, h, found := strings.Cut(size, "x"); found {
					if wi, e1 := strconv.Atoi(w); e1 == nil {
						if hi, e2 := strconv.Atoi(h); e2 == nil {
							width, height = wi, hi
						}
					}
				}
				break
			}
		}
	}
	if v, e := strconv.Atoi(cfg[kind+"_"+level+"_fps"]); e == nil && v >= qualityFpsMin && v <= qualityFpsMax {
		fps = v
	}
	base, pixels, minRate, maxRate := 25, 128*128*8, 12, 350
	if kind != "camera" {
		base, pixels, minRate, maxRate = 70, 640*360*5, 20, 500
	}
	rate := float64(base*width*height*fps) / float64(pixels)
	bitrate := 1000 * int(math.Round(math.Max(float64(minRate), math.Min(float64(maxRate), rate))))
	return VideoProfile{Width: width, Height: height, FrameRate: fps, Bitrate: bitrate}
}

// resolveQuality turns the four picks into the profiles every member
// follows: "default" falls back to the admin's default_<role>_<kind>
// (cl_quality_default) and then to the low preset.
func resolveQuality(cfg map[string]string, levels map[string]string) map[string]VideoProfile {
	out := make(map[string]VideoProfile, len(qualityFields))
	for _, field := range qualityFields {
		kind, role := "camera", "teacher"
		if strings.HasSuffix(field, "Screen") {
			kind = "screen"
		}
		if strings.HasPrefix(field, "student") {
			role = "student"
		}
		level := levels[field]
		if level == "" || !presetLevels[level] {
			level = cfg["default_"+role+"_"+kind]
			if !presetLevels[level] {
				level = "low"
			}
		}
		out[field] = videoProfile(cfg, kind, level)
	}
	return out
}

// ValidateQualityConfig checks an admin quality block before it lands in
// features.quality: only the known keys, with values their source
// accepts (a level, a preset size, or an fps inside the preset bounds).
func ValidateQualityConfig(cfg map[string]string) error {
	for key, value := range cfg {
		switch {
		case strings.HasPrefix(key, "default_"):
			rest := strings.TrimPrefix(key, "default_")
			role, kind, ok := strings.Cut(rest, "_")
			if !ok || (role != "teacher" && role != "student") || (kind != "camera" && kind != "screen") || !presetLevels[value] {
				return ErrInvalid
			}
		case strings.HasSuffix(key, "_size"):
			rest := strings.TrimSuffix(key, "_size")
			kind, level, ok := strings.Cut(rest, "_")
			preset, known := qualityPresets[kind]
			if !ok || !known || !presetLevels[level] {
				return ErrInvalid
			}
			valid := false
			for _, size := range preset.sizes {
				if size == value {
					valid = true
				}
			}
			if !valid {
				return ErrInvalid
			}
		case strings.HasSuffix(key, "_fps"):
			rest := strings.TrimSuffix(key, "_fps")
			kind, level, ok := strings.Cut(rest, "_")
			if !ok || qualityPresets[kind].defaults[level] == [3]int{} || !presetLevels[level] {
				return ErrInvalid
			}
			v, e := strconv.Atoi(value)
			if e != nil || v < qualityFpsMin || v > qualityFpsMax {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	return nil
}

// setQuality mirrors cl_set_quality: staff pick the four per-source
// levels, the server resolves them against the admin config into
// profiles, and the room keeps both for every member. The maps are
// replaced wholesale so snapshots handed out earlier stay immutable.
func (s *Session) setQuality(levels map[string]string, profiles map[string]VideoProfile) error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if err := validateLevels(levels); err != nil {
			return err
		}
		st.levels = levels
		st.profiles = profiles
		st.emit(Event{Kind: QualityLevels, Levels: levels, Profiles: profiles})
		return nil
	})
}
