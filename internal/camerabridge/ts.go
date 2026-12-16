package camerabridge

const (
	// TSPacketSize is the size of an MPEG transport stream packet.
	TSPacketSize = 188

	tsSyncByte = 0x47
	tsNullPID  = 0x1FFF
)

// validTS reports whether a datagram is a whole number of transport stream
// packets, each starting with the sync byte.
func validTS(datagram []byte) bool {
	if len(datagram) == 0 || len(datagram)%TSPacketSize != 0 {
		return false
	}
	for offset := 0; offset < len(datagram); offset += TSPacketSize {
		if datagram[offset] != tsSyncByte {
			return false
		}
	}
	return true
}

// continuityTracker counts continuity counter gaps per PID. It only observes;
// the forwarded bytes are never altered.
type continuityTracker struct {
	last [tsNullPID + 1]int16 // last counter seen per PID, or -1
}

func newContinuityTracker() *continuityTracker {
	t := &continuityTracker{}
	for i := range t.last {
		t.last[i] = -1
	}
	return t
}

// observe checks every packet of a valid datagram and returns the number of
// gaps found.
func (t *continuityTracker) observe(datagram []byte) int {
	gaps := 0
	for offset := 0; offset < len(datagram); offset += TSPacketSize {
		packet := datagram[offset : offset+TSPacketSize]
		pid := int(packet[1]&0x1F)<<8 | int(packet[2])
		if pid == tsNullPID {
			continue
		}
		adaptation := (packet[3] >> 4) & 0x3
		hasPayload := adaptation&0x1 != 0
		if !hasPayload {
			// The counter does not advance without a payload.
			continue
		}
		counter := int16(packet[3] & 0x0F)
		previous := t.last[pid]
		t.last[pid] = counter
		if previous < 0 || counter == previous {
			// First packet of the PID, or the one duplicate the standard allows.
			continue
		}
		if adaptation&0x2 != 0 && packet[4] > 0 && packet[5]&0x80 != 0 {
			// The sender announced a discontinuity.
			continue
		}
		if counter != (previous+1)&0x0F {
			gaps++
		}
	}
	return gaps
}
