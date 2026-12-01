package auth

import "sync"

type Credentials struct{ dummyHash string }

var dummyPasswordHash = sync.OnceValue(func() string {
	hash, err := HashPassword("timing-equalizer-not-a-password")
	if err != nil {
		panic(err)
	}
	return hash
})

func NewCredentials() Credentials { return Credentials{dummyHash: dummyPasswordHash()} }

func (Credentials) Hash(password string) (string, error) { return HashPassword(password) }

func (Credentials) Verify(password, hash string) (bool, error) { return VerifyPassword(password, hash) }

// VerifyDummy balances the work for an unregistered email with a real comparison.
func (c Credentials) VerifyDummy(password string) { _, _ = VerifyPassword(password, c.dummyHash) }

func (Credentials) NewToken() (string, error) { return NewToken() }
