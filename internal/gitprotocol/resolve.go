package gitprotocol

type Resolution interface{ sealedResolution() }

type ResolvedRef struct {
	Name   string
	Target Ref
	Others []string
}

type ResolvedObjectID struct {
	ID   ObjectID
	Refs []string
}

type ResolutionNotFound struct{}

type ResolutionIncomplete struct {
	Missing []string
}

func (ResolvedRef) sealedResolution()          {}
func (ResolvedObjectID) sealedResolution()     {}
func (ResolutionNotFound) sealedResolution()   {}
func (ResolutionIncomplete) sealedResolution() {}

func Candidates(name string) []string {
	return []string{
		name,
		"refs/" + name,
		"refs/tags/" + name,
		"refs/heads/" + name,
		"refs/remotes/" + name,
		"refs/remotes/" + name + "/HEAD",
	}
}

func Resolve(list RefList, name string) (Resolution, error) {
	id, isObjectID := ParseObjectID(name)
	isObjectID = isObjectID && id.Format() == list.Format
	if !isObjectID {
		if err := CheckRefName(name); err != nil {
			return nil, err
		}
	}
	found := make([]string, 0, 6)
	missing := make([]string, 0, 6)
	for _, candidate := range Candidates(name) {
		if _, listed := list.Refs[candidate]; listed {
			found = append(found, candidate)
		} else if !list.Covers(candidate) {
			missing = append(missing, candidate)
		}
	}
	if len(missing) > 0 {
		return ResolutionIncomplete{Missing: missing}, nil
	}
	if isObjectID {
		return ResolvedObjectID{ID: id, Refs: found}, nil
	}
	if len(found) == 0 {
		return ResolutionNotFound{}, nil
	}
	return ResolvedRef{Name: found[0], Target: list.Refs[found[0]], Others: found[1:]}, nil
}
