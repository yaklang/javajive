package types

import "testing"

func TestJDKExceptionHierarchyAndIsKnownNonThrowable(t *testing.T) {
	provider := func(name string) ([]string, bool) {
		switch name {
		case "pkg/CustomCancellation":
			return []string{"java/util/concurrent/CancellationException"}, true
		case "pkg/SubExternal":
			return []string{"ext/pkg/UnknownExternalException"}, true
		case "pkg/PlainData":
			return []string{"java/lang/Object"}, true
		default:
			return nil, false
		}
	}

	for _, tc := range []struct {
		sub  string
		sup  string
		want bool
	}{
		{"java.util.concurrent.CancellationException", "java.lang.IllegalStateException", true},
		{"java.util.concurrent.CancellationException", "java.lang.RuntimeException", true},
		{"java.util.concurrent.CancellationException", "java.lang.Throwable", true},
		{"pkg.CustomCancellation", "java.lang.RuntimeException", true},
		{"pkg.CustomCancellation", "java.lang.Throwable", true},
		{"java.lang.IllegalAccessException", "java.lang.ReflectiveOperationException", true},
		{"java.lang.IllegalAccessException", "java.lang.Throwable", true},
		{"java.security.GeneralSecurityException", "java.lang.Exception", true},
		{"java.security.ProviderException", "java.lang.RuntimeException", true},
		{"java.nio.channels.ClosedChannelException", "java.io.IOException", true},
		{"javax.security.auth.DestroyFailedException", "java.lang.Exception", true},
		{"pkg.PlainData", "java.lang.Throwable", false},
	} {
		if got := IsReferenceSubtypeBridged(tc.sub, tc.sup, provider); got != tc.want {
			t.Fatalf("IsReferenceSubtypeBridged(%q, %q) = %v, want %v", tc.sub, tc.sup, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name string
		want bool
	}{
		{"java.lang.Object", true},
		{"java.lang.String", true},
		{"pkg.PlainData", true},
		{"java.lang.Throwable", false},
		{"java.util.concurrent.CancellationException", false},
		{"pkg.CustomCancellation", false},
		{"ext.pkg.UnknownExternalException", false},
		{"pkg.SubExternal", false},
	} {
		if got := IsKnownNonThrowable(tc.name, provider); got != tc.want {
			t.Fatalf("IsKnownNonThrowable(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
