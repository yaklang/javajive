package javaclassparser

import "testing"

func TestPicocliConcatKeyCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/AutoComplete.class",
		"concat(\"_\",var1,(String)(var7.getKey()),",
	)
}

func TestPicocliQuoteElementsIntSlotIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/CommandLine$UnmatchedArgumentException.class",
		"int var6 = 0;",
	)
}
