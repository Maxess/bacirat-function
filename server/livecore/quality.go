package livecore

// Class42 CL_QUALITY_FIELDS — the four per-source quality picks of
// cl_set_quality: teacherCamera, studentCamera, teacherScreen and
// studentScreen.
var qualityFields = [4]string{"teacherCamera", "studentCamera", "teacherScreen", "studentScreen"}

// cl_quality_options: the plugin default plus the video-presets levels
// (video-presets.json: low, medium, high).
var qualityLevelsValid = map[string]bool{"default": true, "low": true, "medium": true, "high": true}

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

// setQuality mirrors cl_set_quality: staff pick the four per-source
// levels and the room keeps them for every member. The map is replaced
// wholesale so snapshots handed out earlier stay immutable.
func (s *Session) setQuality(levels map[string]string) error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if err := validateLevels(levels); err != nil {
			return err
		}
		st.levels = levels
		st.emit(Event{Kind: QualityLevels, Levels: levels})
		return nil
	})
}
