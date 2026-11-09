package cli //nolint:testpackage // testing the unexported isEmpty guard

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUpdateTailnetSettingsCmd_isEmptyCoversEveryField guards against a new
// setting flag being added to UpdateTailnetSettingsCmd without also being
// added to isEmpty, which would make "update --new-flag" fail with "no tailnet
// settings specified".
func TestUpdateTailnetSettingsCmd_isEmptyCoversEveryField(t *testing.T) {
	t.Parallel()

	assert.True(t, (&UpdateTailnetSettingsCmd{}).isEmpty(), "zero command must be empty")

	typ := reflect.TypeFor[UpdateTailnetSettingsCmd]()
	pointerFields := 0

	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Type.Kind() != reflect.Pointer {
			// Every setting is a pointer so "not passed" is distinct from "false";
			// a non-pointer setting would escape this guard, so name the exceptions.
			require.Equal(t, "Confirm", field.Name, "non-pointer field %s is not covered by isEmpty", field.Name)

			continue
		}

		require.True(t, field.IsExported(), "setting field %s must be exported", field.Name)

		pointerFields++

		t.Run(field.Name, func(t *testing.T) {
			t.Parallel()

			cmd := &UpdateTailnetSettingsCmd{}
			reflect.ValueOf(cmd).Elem().Field(i).Set(reflect.New(field.Type.Elem()))

			assert.False(t, cmd.isEmpty(), "isEmpty ignores field %s", field.Name)
		})
	}

	require.Positive(t, pointerFields, "expected at least one pointer-typed setting field")
}
