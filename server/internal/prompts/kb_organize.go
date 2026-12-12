package prompts

// The knowledge map's daily tidy (docs/assistant/knowledge.md "Daily tidying of topics (Labs)"): placing the points that
// came in since the last tidy under the subtopics their topic has already, and renaming a subtopic whose name is
// clearly off (kb/organize_place); filing a new topic under the topic it belongs to (kb/organize_parent). Both answer
// JSON, and the lane checks every answer against what it listed before anything is written.

// KBOrganizePlace is the placement step's system prompt: MaxRenames is how many subtopics of one topic it may rename.
type KBOrganizePlace struct {
	Language   string // Instruction language; source fields remain unchanged.
	Owner      string
	MaxRenames int
}

// KBOrganizeNode is one existing subtopic as the model is shown it: its number, its path, the points under it and a
// few lines from them. Folded subtopics under it were left out to keep the input small: they have no number.
type KBOrganizeNode struct {
	N            int
	Path         string // the levels joined, "Soil › Drainage"
	Points       int
	Samples      []string
	Folded       int
	FoldedPoints int
}

// KBOrganizePoint is a point that sits at a topic's root and came in since the last tidy.
type KBOrganizePoint struct {
	ID   string
	Kind string
	Text string
}

// KBOrganizeTopic is one topic of a placement call.
type KBOrganizeTopic struct {
	Slug  string
	Name  string
	Note  string
	Nodes []KBOrganizeNode
	New   []KBOrganizePoint
}

// KBOrganizePlaceInput is one placement call's topics.
type KBOrganizePlaceInput struct {
	Language string // Instruction language; source fields remain unchanged.
	Topics   []KBOrganizeTopic
}

func RenderKBOrganizePlace(p KBOrganizePlace) string { return render("kb/organize_place", p) }
func RenderKBOrganizePlaceInput(in KBOrganizePlaceInput) string {
	return render("kb/organize_place_input", in)
}

// KBOrganizeParent is the parent step's system prompt.
type KBOrganizeParent struct {
	Language string // Instruction language; source fields remain unchanged.
	Owner    string
}

// KBOrganizeNewTopic is a topic made since the last tidy, with a few of its points.
type KBOrganizeNewTopic struct {
	Slug   string
	Name   string
	Note   string
	Points []string
}

// KBOrganizeParentChoice is an existing topic a new one may sit under: how many topics sit under it already.
type KBOrganizeParentChoice struct {
	Slug     string
	Name     string
	Note     string
	Children int
}

// KBOrganizeParentInput is one parent call: the new topics and the topics they may go under.
type KBOrganizeParentInput struct {
	Language string // Instruction language; source fields remain unchanged.
	New      []KBOrganizeNewTopic
	Parents  []KBOrganizeParentChoice
}

func RenderKBOrganizeParent(p KBOrganizeParent) string { return render("kb/organize_parent", p) }
func RenderKBOrganizeParentInput(in KBOrganizeParentInput) string {
	return render("kb/organize_parent_input", in)
}
