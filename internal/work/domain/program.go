package domain

// Task programs / kinds that share the task engine but differ in policy.
const (
	ProgramCahiziye        = "cahiziye"
	ProgramImtithal        = "imtithal"
	ProgramQualityQuantity = "quality_quantity"
	ProgramCustom          = "custom"
	ProgramAnnouncement    = "announcement"
)

// Batch sources explain how a work_batch was produced.
const (
	BatchSourceExcel     = "excel"
	BatchSourceChecklist = "checklist"
	BatchSourceManual    = "manual"
)

// ProgramPolicy is the strategy for one task kind (Open/Closed).
type ProgramPolicy interface {
	Code() string
	// RequiresVerification: done only via ready_to_test → STE verify (with photo).
	RequiresVerification() bool
	// AllowsReadyToTest whether submit-for-test is legal.
	AllowsReadyToTest() bool
	// IsAnnouncement: recipients acknowledge "read & understood" instead of RTT.
	IsAnnouncement() bool
}

type fieldWorkPolicy struct{ code string }
type announcementPolicy struct{}

func (p fieldWorkPolicy) Code() string               { return p.code }
func (p fieldWorkPolicy) RequiresVerification() bool { return true }
func (p fieldWorkPolicy) AllowsReadyToTest() bool    { return true }
func (p fieldWorkPolicy) IsAnnouncement() bool       { return false }

func (announcementPolicy) Code() string               { return ProgramAnnouncement }
func (announcementPolicy) RequiresVerification() bool { return false }
func (announcementPolicy) AllowsReadyToTest() bool    { return false }
func (announcementPolicy) IsAnnouncement() bool       { return true }

// PolicyFor returns the strategy for a program code.
func PolicyFor(program string) ProgramPolicy {
	switch program {
	case ProgramCahiziye, ProgramImtithal, ProgramQualityQuantity, ProgramCustom:
		return fieldWorkPolicy{code: program}
	case ProgramAnnouncement:
		return announcementPolicy{}
	default:
		return fieldWorkPolicy{code: ProgramCustom}
	}
}

// ValidProgram reports whether program is a known task kind.
func ValidProgram(program string) bool {
	switch program {
	case ProgramCahiziye, ProgramImtithal, ProgramQualityQuantity, ProgramCustom, ProgramAnnouncement:
		return true
	}
	return false
}

// FieldPrograms are the typed operational + custom field-work kinds.
func FieldPrograms() []string {
	return []string{ProgramCahiziye, ProgramImtithal, ProgramQualityQuantity, ProgramCustom}
}
