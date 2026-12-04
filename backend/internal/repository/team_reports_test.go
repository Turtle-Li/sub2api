package repository

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamCSVTextEscapesFormulas(t *testing.T) {
	for _, input := range []string{"=1+1", "+1", "-7", "@SUM(B1)", "\tx", "\rx", "\nx", "  \t=2"} {
		require.Equal(t, "'"+input, teamCSVText(input))
	}
	for _, input := range []string{"", " ordinary text", "safe=1", "部署"} {
		require.Equal(t, input, teamCSVText(input))
	}
}
