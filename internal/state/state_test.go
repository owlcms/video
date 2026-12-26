package state

import "testing"

func TestStartMessageNames(t *testing.T) {
	oldAthlete, oldDisplayName := CurrentAthlete, CurrentDisplayName
	t.Cleanup(func() { CurrentAthlete, CurrentDisplayName = oldAthlete, oldDisplayName })

	UpdateStateFromStartMessage(`{"athleteName":"SMITH, Katherine","attemptNumber":1,"displayName":"SMITH, Kate","liftType":"SNATCH","session":"M 1"} 60000`)
	if CurrentAthlete != "SMITH, Katherine" || CurrentDisplayName != "SMITH, Kate" {
		t.Fatalf("unexpected names %q %q", CurrentAthlete, CurrentDisplayName)
	}

	// owlcms before version 70 sends only athleteName
	UpdateStateFromStartMessage(`{"athleteName":"DOE, Ann","attemptNumber":1,"liftType":"SNATCH","session":"M 1"} 60000`)
	if CurrentAthlete != "DOE, Ann" || CurrentDisplayName != "DOE, Ann" {
		t.Fatalf("unexpected names %q %q", CurrentAthlete, CurrentDisplayName)
	}
}
