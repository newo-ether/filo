package protocol

// VisibleCatalog removes positively identified drafts only at the browsing
// boundary. A provider can still address an empty session during a native
// create. Neither a default title nor a missing workspace is proof of a draft.
func (p SessionPage) VisibleCatalog() SessionPage {
	hidden := map[string]bool{}
	for _, row := range p.Sessions {
		if row.Draft && !catalogBusy(row.Status.Value) {
			hidden[row.ID] = true
		}
	}
	if len(hidden) == 0 {
		return p
	}
	for _, s := range p.Statuses {
		if s.ActiveTurnID != nil || s.CompletedTurnID != nil || s.RequestID != "" || s.Approval || s.HasUnreadTurn || catalogBusy(s.Status) {
			delete(hidden, s.ID)
		}
	}
	// Keep a parent route when only a child has content.
	for _, row := range p.Sessions {
		if row.ParentID != "" {
			delete(hidden, row.ParentID)
		}
	}
	if len(hidden) == 0 {
		return p
	}
	rows := make([]Session, 0, len(p.Sessions))
	for _, row := range p.Sessions {
		if !hidden[row.ID] {
			rows = append(rows, row)
		}
	}
	p.Sessions = rows
	if p.Statuses != nil {
		statuses := make([]SessionStatus, 0, len(p.Statuses))
		for _, s := range p.Statuses {
			if !hidden[s.ID] {
				statuses = append(statuses, s)
			}
		}
		p.Statuses = statuses
	}
	return p
}

func catalogBusy(s *string) bool {
	return s != nil && (*s == "active" || *s == "running" || *s == "waiting" || *s == "busy")
}
