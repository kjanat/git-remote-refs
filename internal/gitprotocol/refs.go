package gitprotocol

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"
)

type Ref struct {
	ID           ObjectID
	Peeled       OptionalValue[ObjectID]
	SymrefTarget OptionalValue[string]
}

type RefList struct {
	Format   ObjectFormat
	Refs     map[string]Ref
	Unborn   map[string]string
	Prefixes OptionalValue[[]string]
}

func newRefList(format ObjectFormat) RefList {
	return RefList{Format: format, Refs: make(map[string]Ref), Unborn: make(map[string]string)}
}

func (list RefList) Get(name string) (Ref, bool) {
	ref, found := list.Refs[name]
	return ref, found
}

func (list RefList) IsComplete() bool { return !list.Prefixes.IsPresent() }

func (list RefList) Covers(name string) bool {
	prefixes, restricted := list.Prefixes.Get()
	if !restricted {
		return true
	}
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

func (list RefList) Restrict(prefixes []string) (RefList, error) {
	if len(prefixes) == 0 {
		return list, nil
	}
	for _, prefix := range prefixes {
		if err := checkRefPrefix(prefix); err != nil {
			return RefList{}, err
		}
	}
	matchesAnyPrefix := func(name string) bool {
		return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
	}
	restricted := RefList{Format: list.Format, Refs: make(map[string]Ref), Unborn: make(map[string]string)}
	for name, ref := range list.Refs {
		if matchesAnyPrefix(name) {
			restricted.Refs[name] = ref
		}
	}
	for name, target := range list.Unborn {
		if matchesAnyPrefix(name) {
			restricted.Unborn[name] = target
		}
	}
	previous, wasRestricted := list.Prefixes.Get()
	if !wasRestricted {
		restricted.Prefixes = SomeValue(slices.Clone(prefixes))
		return restricted, nil
	}
	intersection := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		for _, old := range previous {
			var overlap string
			switch {
			case strings.HasPrefix(prefix, old):
				overlap = prefix
			case strings.HasPrefix(old, prefix):
				overlap = old
			default:
				continue
			}
			if !slices.Contains(intersection, overlap) {
				intersection = append(intersection, overlap)
			}
		}
	}
	restricted.Prefixes = SomeValue(intersection)
	return restricted, nil
}

func CheckRefName(name string) error {
	invalid := name == "" ||
		name == "@" ||
		strings.HasPrefix(name, "/") ||
		strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") ||
		strings.Contains(name, "//") ||
		strings.Contains(name, "@{")
	if !invalid {
		for index := range len(name) {
			if isForbiddenRefNameByte(name[index]) {
				invalid = true
				break
			}
		}
	}
	if !invalid {
		for component := range strings.SplitSeq(name, "/") {
			if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
				invalid = true
				break
			}
		}
	}
	if invalid {
		return errorWithCode(ErrorCodeInvalidRefName)
	}
	return nil
}

func isForbiddenRefNameByte(character byte) bool {
	switch character {
	case ' ', '~', '^', ':', '?', '*', '[', '\\':
		return true
	default:
		return character < 0x20 || character == 0x7f
	}
}

func checkRefPrefix(prefix string) error {
	if prefix == "" {
		return errorWithCode(ErrorCodeInvalidPrefix)
	}
	for index := range len(prefix) {
		if prefix[index] <= ' ' || prefix[index] == 0x7f {
			return errorWithCode(ErrorCodeInvalidPrefix)
		}
	}
	return nil
}

func utf8RefName(name []byte) (string, error) {
	if !utf8.Valid(name) {
		return "", protocolViolation("ref name is not UTF-8")
	}
	return string(name), nil
}

func advertisedObjectID(format ObjectFormat, text []byte) (ObjectID, error) {
	id, ok := parseObjectIDInFormat(format, text)
	if !ok {
		return ObjectID{}, protocolViolation("invalid object ID")
	}
	return id, nil
}

func parseLegacyAdvertisement(reader *packetReader) (RefList, error) {
	list := newRefList(ObjectFormatSHA1)
	symrefs := make(map[string]string)
	first := true
	for {
		line, more, err := reader.line()
		if err != nil {
			return RefList{}, err
		}
		if !more {
			break
		}
		record, capabilityList, hasCapabilities := bytes.Cut(line, []byte{0})
		if hasCapabilities {
			if !first {
				return RefList{}, protocolViolation("unexpected capability list")
			}
			formatSeen := false
			for capability := range bytes.SplitSeq(capabilityList, []byte(" ")) {
				if pair, isSymref := bytes.CutPrefix(capability, []byte("symref=")); isSymref {
					rawName, rawTarget, hasColon := bytes.Cut(pair, []byte(":"))
					if !hasColon {
						return RefList{}, protocolViolation("invalid symref capability")
					}
					name, err := utf8RefName(rawName)
					if err != nil {
						return RefList{}, err
					}
					target, err := utf8RefName(rawTarget)
					if err != nil {
						return RefList{}, err
					}
					if old, seen := symrefs[name]; seen && old != target {
						return RefList{}, protocolViolation("conflicting symref targets")
					}
					symrefs[name] = target
				}
				// Only the first object-format determines the width of advertised IDs.
				if formatName, isFormat := bytes.CutPrefix(capability, []byte("object-format=")); !formatSeen && isFormat {
					formatSeen = true
					format, known := objectFormatFromName(formatName)
					if !known {
						return RefList{}, errorWithCode(ErrorCodeUnsupportedObjectFormat)
					}
					list.Format = format
				}
			}
		}
		first = false
		if len(record) < list.Format.HexLength() {
			return RefList{}, protocolViolation("short ref record")
		}
		hexID, rawName := record[:list.Format.HexLength()], record[list.Format.HexLength():]
		rawName, hasSeparator := bytes.CutPrefix(rawName, []byte(" "))
		if !hasSeparator {
			return RefList{}, protocolViolation("missing ref name")
		}
		id, err := advertisedObjectID(list.Format, hexID)
		if err != nil {
			return RefList{}, err
		}
		if bytes.Equal(rawName, []byte("capabilities^{}")) {
			if !id.IsNull() {
				return RefList{}, protocolViolation("capabilities^{} must use the null object ID")
			}
			continue
		}
		name, err := utf8RefName(rawName)
		if err != nil {
			return RefList{}, err
		}
		if name == "" {
			return RefList{}, protocolViolation("missing ref name")
		}
		if base, isPeeled := strings.CutSuffix(name, "^{}"); isPeeled {
			tag, found := list.Refs[base]
			if !found {
				return RefList{}, protocolViolation("peeled entry without its ref")
			}
			if tag.Peeled.IsPresent() {
				return RefList{}, protocolViolation("duplicate peeled entry")
			}
			tag.Peeled = SomeValue(id)
			list.Refs[base] = tag
			continue
		}
		if _, duplicate := list.Refs[name]; duplicate {
			return RefList{}, protocolViolation("duplicate ref name")
		}
		list.Refs[name] = Ref{ID: id}
	}
	if !reader.isEmpty() {
		return RefList{}, protocolViolation("unexpected data after flush")
	}
	if first {
		return RefList{}, protocolViolation("empty ref advertisement")
	}
	for name, target := range symrefs {
		if entry, found := list.Refs[name]; found {
			entry.SymrefTarget = SomeValue(target)
			list.Refs[name] = entry
		} else {
			list.Unborn[name] = target
		}
	}
	return list, nil
}

func (remote *Remote) LsRefsRequest(capabilities Capabilities, prefixes []string) (HTTPRequest, error) {
	if _, present := capabilities.Lookup("ls-refs"); !present {
		return HTTPRequest{}, unsupportedFeature("ls-refs")
	}
	var writer packetWriter
	if err := writer.line("command=ls-refs"); err != nil {
		return HTTPRequest{}, err
	}
	if err := capabilities.writeObjectFormat(&writer); err != nil {
		return HTTPRequest{}, err
	}
	writer.delimiter()
	if err := writer.line("peel"); err != nil {
		return HTTPRequest{}, err
	}
	if err := writer.line("symrefs"); err != nil {
		return HTTPRequest{}, err
	}
	if capabilities.Supports("ls-refs", "unborn") {
		if err := writer.line("unborn"); err != nil {
			return HTTPRequest{}, err
		}
	}
	for _, prefix := range prefixes {
		if err := checkRefPrefix(prefix); err != nil {
			return HTTPRequest{}, err
		}
		if err := writer.line("ref-prefix " + prefix); err != nil {
			return HTTPRequest{}, err
		}
	}
	writer.flush()
	return remote.post(writer.finish()), nil
}

func ParseLsRefs(capabilities Capabilities, response HTTPResponse, prefixes []string) (RefList, error) {
	format := capabilities.ObjectFormat()
	body, err := successfulResponseBody(response, resultContentType)
	if err != nil {
		return RefList{}, err
	}
	return parseRefs(format, newPacketReader(body), prefixes)
}

func parseRefs(format ObjectFormat, reader *packetReader, prefixes []string) (RefList, error) {
	list := newRefList(format)
	for {
		line, more, err := reader.line()
		if err != nil {
			return RefList{}, err
		}
		if !more {
			break
		}
		firstField, rest, hasName := bytes.Cut(line, []byte(" "))
		if !hasName {
			return RefList{}, protocolViolation("short ref record")
		}
		rawName, rawAttributes, _ := bytes.Cut(rest, []byte(" "))
		if len(rawName) == 0 {
			return RefList{}, protocolViolation("empty ref name")
		}
		name, err := utf8RefName(rawName)
		if err != nil {
			return RefList{}, err
		}
		_, duplicateRef := list.Refs[name]
		_, duplicateUnborn := list.Unborn[name]
		if duplicateRef || duplicateUnborn {
			return RefList{}, protocolViolation("duplicate ref name")
		}
		var peeled OptionalValue[ObjectID]
		var symrefTarget OptionalValue[string]
		for attribute := range bytes.SplitSeq(rawAttributes, []byte(" ")) {
			if rawTarget, isSymref := bytes.CutPrefix(attribute, []byte("symref-target:")); isSymref {
				target, err := utf8RefName(rawTarget)
				if err != nil {
					return RefList{}, err
				}
				if old, seen := symrefTarget.Get(); seen && old != target {
					return RefList{}, protocolViolation("conflicting symref targets")
				}
				symrefTarget = SomeValue(target)
			} else if hexID, isPeeled := bytes.CutPrefix(attribute, []byte("peeled:")); isPeeled {
				id, err := advertisedObjectID(format, hexID)
				if err != nil {
					return RefList{}, err
				}
				if peeled.IsPresent() {
					return RefList{}, protocolViolation("duplicate peeled entry")
				}
				peeled = SomeValue(id)
			}
		}
		if bytes.Equal(firstField, []byte("unborn")) {
			target, hasTarget := symrefTarget.Get()
			if !hasTarget {
				return RefList{}, protocolViolation("unborn ref without symref target")
			}
			list.Unborn[name] = target
			continue
		}
		id, err := advertisedObjectID(format, firstField)
		if err != nil {
			return RefList{}, err
		}
		list.Refs[name] = Ref{ID: id, Peeled: peeled, SymrefTarget: symrefTarget}
	}
	if !reader.isEmpty() {
		return RefList{}, protocolViolation("unexpected data after flush")
	}
	return list.Restrict(prefixes)
}
