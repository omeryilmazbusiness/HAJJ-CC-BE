package domain

// Operational programs that share the task engine but differ in provenance
// and lifecycle policy (Open/Closed: new programs add a policy, not a table).
const (
	ProgramCahiziye         = "cahiziye"
	ProgramImtithal         = "imtithal"
	ProgramQualityQuantity  = "quality_quantity"
)

// Batch sources explain how a work_batch was produced.
const (
	BatchSourceExcel     = "excel"
	BatchSourceChecklist = "checklist"
	BatchSourceManual    = "manual"
)

// ProgramPolicy is the strategy for one operational program.
type ProgramPolicy interface {
	Code() string
	// RequiresVerification means done is reached only via ready_to_test → verify.
	RequiresVerification() bool
	// AllowsReadyToTest whether submit-for-test is a legal transition.
	AllowsReadyToTest() bool
}

type cahiziyePolicy struct{}
type imtithalPolicy struct{}
type qqPolicy struct{}

func (cahiziyePolicy) Code() string               { return ProgramCahiziye }
func (cahiziyePolicy) RequiresVerification() bool { return false }
func (cahiziyePolicy) AllowsReadyToTest() bool    { return true } // optional inspection gate

func (imtithalPolicy) Code() string               { return ProgramImtithal }
func (imtithalPolicy) RequiresVerification() bool { return true }
func (imtithalPolicy) AllowsReadyToTest() bool    { return true }

func (qqPolicy) Code() string               { return ProgramQualityQuantity }
func (qqPolicy) RequiresVerification() bool { return false }
func (qqPolicy) AllowsReadyToTest() bool    { return false }

// PolicyFor returns the strategy for a program code; unknown → Quality & Quantity.
func PolicyFor(program string) ProgramPolicy {
	switch program {
	case ProgramCahiziye:
		return cahiziyePolicy{}
	case ProgramImtithal:
		return imtithalPolicy{}
	case ProgramQualityQuantity:
		return qqPolicy{}
	default:
		return qqPolicy{}
	}
}

// ValidProgram reports whether program is one of the three operational programs.
func ValidProgram(program string) bool {
	switch program {
	case ProgramCahiziye, ProgramImtithal, ProgramQualityQuantity:
		return true
	}
	return false
}
