package resource

import "errors"

func IsAdmissionRejected(err error) bool {
	if IsPendingRejected(err) || errors.Is(err, ErrTCPWorkCapacity) || errors.Is(err, ErrAuthorizedUDPCapacity) || errors.Is(err, ErrInboundTransport) || errors.Is(err, ErrInboundAuth) || errors.Is(err, ErrConnectionAuth) || errors.Is(err, ErrOutboundSlots) || errors.Is(err, ErrPeerOutboundSlots) || errors.Is(err, ErrListenerCapacity) {
		return true
	}
	var classified interface{ AdmissionRejected() bool }
	return errors.As(err, &classified) && classified.AdmissionRejected()
}
