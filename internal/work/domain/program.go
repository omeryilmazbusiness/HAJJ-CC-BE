package domain

// Operational programs that share the task engine but differ in provenance
// and lifecycle policy (Open/Closed: new programs add a policy, not a table).
const (
	ProgramCahiziye        = "cahiziye"
	ProgramImtithal        = "imtithal"
	ProgramQualityQuantity = "quality_quantity"
)

// Batch sources explain how a work_batch was produced.
const (
	BatchSourceExcel     = "excel"
	BatchSourceChecklist = "checklist"
	BatchSourceManual    = "manual"
)

// ProgramPolicy is the strategy for one operational program.
// All three programs close the same way: evidence → ready_to_test → STE verify → done.
type ProgramPolicy interface {
	Code() string
	// RequiresVerification means done is reached only via ready_to_test → verify.
	RequiresVerification() bool
	// AllowsReadyToTest whether submit-for-test is a legal transition.
	AllowsReadyToTest() bool
}

type verificationPolicy struct{ code string }

func (p verificationPolicy) Code() string               { return p.code }
func (p verificationPolicy) RequiresVerification() bool { return true }
func (p verificationPolicy) AllowsReadyToTest() bool    { return true }

// PolicyFor returns the strategy for a program code.
// Unknown codes still get the shared field-verification gate.
func PolicyFor(program string) ProgramPolicy {
	switch program {
	case ProgramCahiziye, ProgramImtithal, ProgramQualityQuantity:
		return verificationPolicy{code: program}
	default:
		return verificationPolicy{code: ProgramQualityQuantity}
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
