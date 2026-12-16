package admin

// SetIterationsForTesting lowers the password hashing work factor. Tests in
// other packages call it so they do not spend seconds hashing passwords.
// Never call it outside tests.
func SetIterationsForTesting(n int) {
	iterations = n
}
