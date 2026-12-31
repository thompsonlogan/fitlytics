package muscles

type MuscleList struct {
	Muscles []Muscle `json:"muscles"`
} // @name MuscleList

type Muscle struct {
	Value       string `json:"value"`
	DisplayName string `json:"display_name"`
} // @name Muscle
