package auth

// MaxTrackedClients and TrackedClients let the external tests check the
// throttle's memory bound without exporting it.
const MaxTrackedClients = maxTrackedClients

func TrackedClients(a *Auth) int { return a.throttle.size() }
