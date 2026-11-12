package tunnel

import (
	"errors"
	"fmt"

	"hyperrelay/pkg/resource"
)

type EstablishmentStage string

const (
	StagePhysical      EstablishmentStage = "physical"
	StageOpen          EstablishmentStage = "open"
	StageAuthorization EstablishmentStage = "authorization"
	StageResource      EstablishmentStage = "resource"
	StageTarget        EstablishmentStage = "target"
	StageProtocol      EstablishmentStage = "protocol"
)

var ErrRemoteResource = errors.New("remote admission rejected")
var ErrRemoteTarget = errors.New("remote target dial failed")
var ErrRemoteProtocol = errors.New("remote packet mode unsupported")

// Error text intentionally omits addresses, identity material and provider URIs.
type EstablishmentError struct {
	Stage  EstablishmentStage
	Remote bool
	Cause  error
}

func (e *EstablishmentError) Error() string {
	return fmt.Sprintf("tunnel establishment failed: stage=%s remote=%t", e.Stage, e.Remote)
}
func (e *EstablishmentError) Unwrap() error           { return e.Cause }
func (e *EstablishmentError) TargetFailure() bool     { return e.Stage == StageTarget }
func (e *EstablishmentError) AdmissionRejected() bool { return e.Stage == StageResource }
func stageError(stage EstablishmentStage, err error) error {
	if err == nil {
		return nil
	}
	var known *EstablishmentError
	if errors.As(err, &known) {
		return err
	}
	if resource.IsAdmissionRejected(err) {
		stage = StageResource
	}
	return &EstablishmentError{Stage: stage, Cause: err}
}

// Keep success=0 and legacy target failure=1. Older clients reject every nonzero
// value; new clients still understand old peers' generic failure replies.
func dialReply(err error) byte {
	if err == nil {
		return 0
	}
	if errors.Is(err, ErrTunnelAuthorization) {
		return 2
	}
	if resource.IsAdmissionRejected(err) {
		return 3
	}
	return 1
}
func readDialReply(status byte) error {
	switch status {
	case 0:
		return nil
	case 1:
		return &EstablishmentError{Stage: StageTarget, Remote: true, Cause: ErrRemoteTarget}
	case 2:
		return &EstablishmentError{Stage: StageAuthorization, Remote: true, Cause: ErrTunnelAuthorization}
	case 3:
		return &EstablishmentError{Stage: StageResource, Remote: true, Cause: ErrRemoteResource}
	default:
		return &EstablishmentError{Stage: StageProtocol, Remote: true, Cause: ErrRemoteProtocol}
	}
}
