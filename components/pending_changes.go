package components

import (
	"errors"
	"slices"

	"github.com/jorgerojas26/lazysql/models"
)

// A pending change looks for the key that its row has in the database. The
// order of the changes makes sure that it still finds this row and no other:
//   - The key of a row is changed by its last update. Later edits of the row
//     join that update, and a delete of the row runs before it.
//   - A row gets the old key of another row after the changes of that row.

// rowHasKey reports whether the row of a change has the key that target looks
// for, before the change or, if after is set, because of it.
func rowHasKey(change, target models.DBDMLChange, after bool) bool {
	if change.Database != target.Database || change.Table != target.Table || (after && change.Type == models.DMLDeleteType) {
		return false
	}

	found := false
	for _, key := range target.PrimaryKeyInfo {
		var value any
		if i := slices.IndexFunc(change.PrimaryKeyInfo, func(info models.PrimaryKeyInfo) bool { return info.Name == key.Name }); i >= 0 {
			value = change.PrimaryKeyInfo[i].Value
		}
		if i := valueIndex(change, key.Name); i >= 0 && after {
			value = change.Values[i].Value
		}
		if value == nil {
			continue
		}
		if value != key.Value {
			return false
		}
		found = true
	}

	return found
}

func valueIndex(change models.DBDMLChange, column string) int {
	return slices.IndexFunc(change.Values, func(value models.CellValue) bool { return value.Column == column })
}

// addPendingChange returns the changes after a row was deleted or one of its
// cells was edited. A second delete takes the first one back, and so does an
// edit that restores the original value.
func addPendingChange(changes []models.DBDMLChange, change models.DBDMLChange, original string) ([]models.DBDMLChange, error) {
	changes = slices.Clone(changes)
	value := change.Values[0]

	for i, other := range changes {
		if other.Type != models.DMLDeleteType || !rowHasKey(other, change, false) {
			continue
		}
		if change.Type == models.DMLDeleteType {
			return slices.Delete(changes, i, i+1), nil
		}
		return nil, errors.New("this row is marked for deletion, undo that to edit it")
	}

	for i, other := range changes {
		column := valueIndex(other, value.Column)
		if change.Type != models.DMLUpdateType || column < 0 || !rowHasKey(other, change, false) {
			continue
		}
		values := slices.Clone(other.Values)
		if value.Value != original {
			values[column] = value
		} else if values = slices.Delete(values, column, column+1); len(values) == 0 {
			return slices.Delete(changes, i, i+1), nil
		}
		changes[i].Values = values
		return changes, checkLaterChanges(changes, i)
	}

	if change.Type == models.DMLUpdateType && value.Type == models.String && value.Value == original {
		return changes, nil
	}

	// The first change that takes the key from this row or gives it to another.
	position := slices.IndexFunc(changes, func(other models.DBDMLChange) bool {
		return rowHasKey(other, change, false) != rowHasKey(other, change, true)
	})
	switch {
	case position < 0:
		return append(changes, change), nil
	case change.Type == models.DMLUpdateType && rowHasKey(changes[position], change, false):
		changes[position].Values = append(slices.Clone(changes[position].Values), value)
	default:
		changes = slices.Insert(changes, position, change)
	}

	return changes, checkLaterChanges(changes, position)
}

// checkLaterChanges returns an error if the change at the given position gives
// its row the key that a later change needs to find another row.
func checkLaterChanges(changes []models.DBDMLChange, position int) error {
	for _, later := range changes[position+1:] {
		if changes[position].Type != models.DMLDeleteType && rowHasKey(changes[position], later, true) != rowHasKey(changes[position], later, false) {
			return errors.New("another changed row still needs these values, save or undo that change first")
		}
	}

	return nil
}
