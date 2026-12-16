package admin

// Hashing at the production work factor would make tests slow.
func init() { iterations = 1_000 }
