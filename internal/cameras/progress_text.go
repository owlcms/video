package cameras

import (
	"strings"
	"unicode"

	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/recording"
)

// detectionProgressUpdateForTag gives the texts to show for a progress message.
// The payload is the name of a source or of an encoder, sometimes followed by a
// detail.
func detectionProgressUpdateForTag(tag, payload string) (detectionProgressUpdate, bool) {
	name, detail := recording.ProgressPayloadParts(payload)
	nameAndDetail := name
	if detail != "" {
		nameAndDetail += ": " + detail
	}

	scanning := detectionProgressUpdate{stage: i18n.T("Progress.Scanning")}
	verifying := detectionProgressUpdate{stage: i18n.T("Progress.Verifying")}
	starting := detectionProgressUpdate{stage: i18n.T("Progress.StartingStreams")}

	switch tag {
	case recording.ProgPreparing:
		return scanning.withDetail(i18n.T("Progress.Preparing")), true
	case recording.ProgLocalSource, recording.ProgRTSPSource:
		return scanning.withDetail(i18n.T("Progress.CheckingSource", payload)).withStatus(payload, "... "+payload), true
	case recording.ProgEncoder:
		return scanning.withDetail(i18n.T("Progress.CheckingEncoder", payload)), true
	case recording.ProgEncoderUnconfigured:
		return scanning.withDetail(detail+": "+name).withStatus("encoderConfig:"+name, "- "+nameAndDetail), true
	case recording.ProgListing:
		return scanning.withDetail(i18n.T("Progress.Listing", payload)), true
	case recording.ProgHwMsg, recording.ProgCheckingEncoders:
		return scanning.withDetail(i18n.T("Progress.CheckingHardware")), true
	case recording.ProgDetectedSource:
		return scanning.withDetail(i18n.T("Progress.Detected", payload)).withStatus(payload, "... "+payload), true
	case recording.ProgSkippedSource:
		return scanning.withDetail(i18n.T("Progress.Skipped", payload)).withStatus(payload, "- "+payload), true
	case recording.ProgCheckingRTSP:
		return scanning.withDetail(i18n.T("Progress.CheckingRTSP")), true
	case recording.ProgCheckingLocal:
		return scanning.withDetail(i18n.T("Progress.CheckingLocal")), true
	case recording.ProgInventoryReady:
		return scanning.withDetail(i18n.T("Progress.ScanComplete")), true
	case recording.ProgError:
		return scanning.withDetail(payload).withStatus("error:"+payload, "X "+payload).asError(), true
	case recording.ProgStreamsAll:
		return verifying.withDetail(i18n.T("Progress.StreamCount", payload)), true
	case recording.ProgStreamPrep:
		return verifying.withDetail(i18n.T("Progress.PreparingStream", payload)).withStatus(payload, "... "+payload), true
	case recording.ProgStreamTest:
		return verifying.withDetail(i18n.T("Progress.TestingStream", payload)).withStatus(payload, "... "+payload), true
	case recording.ProgValidatePassed:
		return verifying.withDetail(i18n.T("Progress.Validated", payload)).withStatus(payload, "✓ "+payload), true
	case recording.ProgValidateFailed:
		return verifying.withDetail(i18n.T("Progress.Diagnosing", nameAndDetail)).withStatus(name, "X "+nameAndDetail).asError(), true
	case recording.ProgStreamStart:
		return starting.withDetail(i18n.T("Cameras.Starting", payload)).withStatus(payload, "✓ "+payload), true
	case recording.ProgStreamFailed:
		return starting.withDetail(i18n.T("Progress.StartupFailed", nameAndDetail)).asError(), true
	default:
		return detectionProgressUpdate{}, false
	}
}

func (u detectionProgressUpdate) withDetail(detail string) detectionProgressUpdate {
	u.detail = detail
	return u
}

// withStatus sets the line of a source in the list of the dialog. The next
// message with the same key replaces it.
func (u detectionProgressUpdate) withStatus(key, message string) detectionProgressUpdate {
	u.statusKey = key
	u.statusMessage = message
	return u
}

func (u detectionProgressUpdate) asError() detectionProgressUpdate {
	u.hasError = true
	u.statusHasError = true
	return u
}

func renderProgressActionText(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return ""
	}

	if update, ok := simplifyDetectionProgress(trimmed); ok {
		if detail := strings.TrimSpace(update.detail); detail != "" {
			return detail
		}
		if status := strings.TrimSpace(update.statusMessage); status != "" {
			return status
		}
		if stage := strings.TrimSpace(update.stage); stage != "" {
			return stage
		}
	}

	return sanitizeProgressActionText(trimmed)
}

func sanitizeProgressActionText(message string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, message)

	return strings.Join(strings.Fields(cleaned), " ")
}
