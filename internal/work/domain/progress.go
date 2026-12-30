package domain

import "github.com/google/uuid"

// HistoryDays is how far the progress looks back, today included.
const HistoryDays = 15

// Progress says how far the three programmes are, counted in places of work.
type Progress struct {
	Places  []PlaceProgress
	History []SectorHistory
	Limits  []SectorLimits
}

// PlaceProgress adds up one programme in one camp, or in one tent when asked
// for. Work for a whole region or
// sector stands without the levels below it.
type PlaceProgress struct {
	SectorID, RegionID, CampID, TentID uuid.UUID
	Program                            string
	Total, Done                        int
}

// SectorHistory is how one programme stood on each of the last days, the
// oldest first and now last.
type SectorHistory struct {
	SectorID    uuid.UUID
	Program     string
	Total, Done [HistoryDays]int
}

// SectorLimits counts the tasks with a time limit that are finished or whose
// time is over, and those of them that were finished in time.
type SectorLimits struct {
	SectorID    uuid.UUID
	Due, InTime int
}
