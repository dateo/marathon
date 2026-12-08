package main

// SyncSuggestions puts the next prompt Claude Code suggests after a turn on the
// session's finished-turn item, as agent's relay reads it from the input box
// (shown dimmed; Claude Code writes it nowhere else). It goes again when the
// box shows none: the person typed, or the session runs.
func (s *Store) SyncSuggestions(agent string, sessions []SessionActivity) {
	want := map[string]string{}
	for _, a := range sessions {
		if a.SessionID != "" {
			want[a.SessionID] = a.Suggestion
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, e := range s.items {
		if e.Agent != agent || e.Kind != "idle" || e.Status != "pending" {
			continue
		}
		if sug, ok := want[e.SessionID]; ok && sug != e.Suggestion {
			e.Suggestion = sug
			e.A2UI = Surface(&e.Item)
			changed = true
		}
	}
	if changed {
		s.bump()
	}
}
