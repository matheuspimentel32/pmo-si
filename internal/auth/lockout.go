package auth

import "time"

// Parâmetros de bloqueio aprovados no G1 (seção 4.5).
const (
	MaxFailures  = 5
	LockDuration = 15 * time.Minute
)

// IsLocked diz se a conta está bloqueada agora.
func IsLocked(lockedUntil *time.Time, now time.Time) bool {
	return lockedUntil != nil && now.Before(*lockedUntil)
}

// LockUntil devolve o fim do bloqueio que começa agora.
func LockUntil(now time.Time) time.Time { return now.Add(LockDuration) }
