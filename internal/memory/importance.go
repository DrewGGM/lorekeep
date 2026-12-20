package memory

// ObservationKind classifies what a character perceived, for its
// importance (architecture §8).
type ObservationKind string

// The kinds of the importance table.
const (
	ObsMovement      ObservationKind = "movement"       // someone arrived or left
	ObsOwnRejected   ObservationKind = "own_rejected"   // the engine refused my proposal
	ObsOverheard     ObservationKind = "overheard"      // a line addressed to another
	ObsAddressed     ObservationKind = "addressed"      // a line addressed to me
	ObsRumor         ObservationKind = "rumor"          // a rumour received
	ObsTrustAdjusted ObservationKind = "trust_adjusted" // a trust step of magnitude 5 or more
	ObsFactShared    ObservationKind = "fact_shared"    // lore shared or received
	ObsItem          ObservationKind = "item"           // an item given or received
	ObsCommitment    ObservationKind = "commitment"     // a commitment made or broken
	ObsReflection    ObservationKind = "reflection"     // my own reflection
)

var importance = map[ObservationKind]int{
	ObsMovement:      2,
	ObsOwnRejected:   2,
	ObsOverheard:     3,
	ObsAddressed:     4,
	ObsRumor:         5,
	ObsTrustAdjusted: 6,
	ObsFactShared:    6,
	ObsItem:          7,
	ObsCommitment:    7,
	ObsReflection:    8,
}

// ImportanceFor returns the importance of an observation of kind k. A line
// addressed to the character that names a world entity by its alias earns
// one point more; mentionsEntity counts for no other kind. An unknown kind
// returns 0, which the schema refuses.
func ImportanceFor(k ObservationKind, mentionsEntity bool) int {
	n := importance[k]
	if k == ObsAddressed && mentionsEntity {
		n++
	}
	return n
}
