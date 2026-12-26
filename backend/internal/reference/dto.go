package reference

// MuscleList is the set of values of the DB `muscle` enum, in enum order. The
// frontend uses it to populate the History muscle filter (and, later, the
// exercise editor / analytics) without keeping its own copy of the enum.
type MuscleList struct {
	Muscles []string `json:"muscles"`
} // @name MuscleList
