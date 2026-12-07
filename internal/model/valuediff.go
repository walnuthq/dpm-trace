package model

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ValueChange is one leaf that differs between two Daml values, addressed by
// a path such as terms.price.amount or inputHoldingCids[1].
type ValueChange struct {
	Path    string
	Left    any
	Right   any
	LeftOK  bool
	RightOK bool
}

// ValueChanges walks two Ledger API JSON values and returns every leaf that
// differs, in key order. Records recurse by field, lists by index, and a
// variant recurses into its value only while both sides carry the same tag.
func ValueChanges(path string, left, right any) []ValueChange {
	var out []ValueChange
	collectValueChanges(path, left, true, right, true, &out)
	return out
}

func collectValueChanges(path string, left any, leftOK bool, right any, rightOK bool, out *[]ValueChange) {
	if leftOK && rightOK && ComparableEqual(left, right) {
		return
	}
	if leftOK && rightOK {
		leftObj, leftIsObj := left.(*Object)
		rightObj, rightIsObj := right.(*Object)
		leftList, leftIsList := left.([]any)
		rightList, rightIsList := right.([]any)
		switch {
		case leftIsObj && rightIsObj:
			leftTag, leftVariant := VariantTag(leftObj)
			rightTag, rightVariant := VariantTag(rightObj)
			if leftVariant || rightVariant {
				if leftVariant && rightVariant && leftTag == rightTag {
					l, _ := leftObj.Get("value")
					r, _ := rightObj.Get("value")
					collectValueChanges(path, l, true, r, true, out)
					return
				}
				break
			}
			for _, key := range unionSortedKeys(leftObj, rightObj) {
				l, lok := leftObj.Get(key)
				r, rok := rightObj.Get(key)
				collectValueChanges(joinPath(path, key), l, lok, r, rok, out)
			}
			return
		case leftIsList && rightIsList:
			n := max(len(leftList), len(rightList))
			for i := 0; i < n; i++ {
				var l, r any
				lok, rok := i < len(leftList), i < len(rightList)
				if lok {
					l = leftList[i]
				}
				if rok {
					r = rightList[i]
				}
				collectValueChanges(fmt.Sprintf("%s[%d]", path, i), l, lok, r, rok, out)
			}
			return
		}
	}
	*out = append(*out, ValueChange{Path: path, Left: left, Right: right, LeftOK: leftOK, RightOK: rightOK})
}

// VariantTag reports whether obj is a Ledger API variant, {"tag", "value"}.
func VariantTag(obj *Object) (string, bool) {
	if obj == nil || obj.Len() != 2 {
		return "", false
	}
	tag, ok := obj.Get("tag")
	if !ok {
		return "", false
	}
	if _, ok := obj.Get("value"); !ok {
		return "", false
	}
	text, ok := tag.(string)
	return text, ok
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func unionSortedKeys(a, b *Object) []string {
	seen := map[string]bool{}
	var keys []string
	for _, obj := range []*Object{a, b} {
		for _, key := range obj.Keys() {
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// ComparableEqual compares two values the way compare reports them: numbers
// and strings compare as strings, so 1 and "1" are the same value.
func ComparableEqual(a, b any) bool {
	encodedA, errA := Encode(comparableValue(a))
	encodedB, errB := Encode(comparableValue(b))
	if errA != nil || errB != nil {
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
	return string(encodedA) == string(encodedB)
}

func comparableValue(value any) any {
	switch v := value.(type) {
	case *Object:
		out := NewObject()
		keys := v.Keys()
		sort.Strings(keys)
		for _, key := range keys {
			item, _ := v.Get(key)
			out.Set(key, comparableValue(item))
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, comparableValue(item))
		}
		return out
	case nil:
		return nil
	case bool:
		return v
	case string:
		return v
	case json.Number:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

// ShortTemplate drops the package id from a Module:Entity template id.
func ShortTemplate(template string) string {
	parts := strings.Split(template, ":")
	if len(parts) >= 3 {
		return strings.Join(parts[1:], ":")
	}
	return template
}

// eventKey is the identity two events are paired by: kind, template, choice.
func eventKey(kind, template, choice string) string {
	return kind + "\x00" + ShortTemplate(template) + "\x00" + choice
}

func eventLabel(kind, template, choice string) string {
	label := kind + " " + ShortTemplate(template)
	if choice != "" {
		label += "." + choice
	}
	return label
}

// rowChanges lists the value and result changes of paired events, children
// included. Events pair by position and key, as the text views pair them.
func rowChanges(left, right []CompareRow, out *[]any) {
	for i := 0; i < min(len(left), len(right)); i++ {
		l, r := left[i], right[i]
		if eventKey(l.Kind, l.Template, l.Choice) != eventKey(r.Kind, r.Template, r.Choice) {
			continue
		}
		label := eventLabel(l.Kind, l.Template, l.Choice)
		appendChanges(out, l.EventID, label, ValueChanges("", l.Value, r.Value))
		appendChanges(out, l.EventID, label, ValueChanges("result", l.Result, r.Result))
		rowChanges(l.Children, r.Children, out)
	}
}

// commandChanges pairs prepared commands with committed root events, for a
// prepared artifact whose transaction could not be decoded.
func commandChanges(commands []CommandRow, roots []CompareRow, out *[]any) {
	for i := 0; i < min(len(commands), len(roots)); i++ {
		c, r := commands[i], roots[i]
		if eventKey(c.Kind, c.Template, c.Choice) != eventKey(r.Kind, r.Template, r.Choice) {
			continue
		}
		appendChanges(out, r.EventID, eventLabel(c.Kind, c.Template, c.Choice), ValueChanges("", c.Value, r.Value))
	}
}

func appendChanges(out *[]any, eventID, label string, changes []ValueChange) {
	for _, change := range changes {
		path := change.Path
		if path == "" {
			path = "value"
		}
		// "change" tells a missing side from a side whose value is null.
		kind := "changed"
		switch {
		case !change.LeftOK:
			kind = "added"
		case !change.RightOK:
			kind = "removed"
		}
		entry := map[string]any{
			"eventId": eventID,
			"event":   label,
			"path":    path,
			"change":  kind,
			"left":    nil,
			"right":   nil,
		}
		if change.LeftOK {
			entry["left"] = change.Left
		}
		if change.RightOK {
			entry["right"] = change.Right
		}
		*out = append(*out, entry)
	}
}
