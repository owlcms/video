package access

import "errors"

// ErrTokenNotKept means the token was made before token values were kept, so
// only its hash is known: regenerating it makes one whose links can be copied.
var ErrTokenNotKept = errors.New("this token was made before tokens could be copied again: regenerate it once to copy it")

// ViewerToken returns the value of a named viewer token, for copying its links.
func (s *Service) ViewerToken(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return "", s.loadErr
	}
	if s.data.Viewer != nil {
		for _, record := range s.data.Viewer.Tokens {
			if record.ID != id {
				continue
			}
			if record.Encrypted == "" {
				return "", ErrTokenNotKept
			}
			return s.open(record.Encrypted)
		}
	}
	return "", errors.New("token not found")
}

// ViewerTokenKept reports whether the value of a named viewer token can be
// copied: false for tokens made before values were kept.
func (s *Service) ViewerTokenKept(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Viewer != nil {
		for _, record := range s.data.Viewer.Tokens {
			if record.ID == id {
				return record.Encrypted != ""
			}
		}
	}
	return false
}
