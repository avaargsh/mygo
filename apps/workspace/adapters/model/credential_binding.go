package model

// CredentialBinding tracks the last observed editable connection. The UI owns
// the credential; this guard never stores a copy of it. Observe the binding
// before exposing the credential field and again before any network action.
// The zero value accepts the initial binding. All later changes discard an
// unsent credential, including a change back to an earlier binding.
type CredentialBinding struct {
	initialized bool
	endpoint    string
	model       string
}

// Observe reports whether a nonempty credential was discarded.
func (b *CredentialBinding) Observe(endpoint, modelName string, credential *string) bool {
	changed := b.initialized && (b.endpoint != endpoint || b.model != modelName)
	b.initialized, b.endpoint, b.model = true, endpoint, modelName
	if !changed || *credential == "" {
		return false
	}
	*credential = ""
	return true
}
