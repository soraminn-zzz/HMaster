//go:build windows

package macro

import (
	"testing"
	"unsafe"
)

func TestWin32InputStructSizes(t *testing.T) {
	kbdSize := unsafe.Sizeof(keybdInputUnion{})
	mouseSize := unsafe.Sizeof(mouseInputUnion{})

	if kbdSize != mouseSize {
		t.Fatalf("struct sizes mismatch: keybd=%d, mouse=%d", kbdSize, mouseSize)
	}

	var want uintptr = 28
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 40
	}
	if kbdSize != want {
		t.Fatalf("unexpected INPUT union size: got %d, want %d", kbdSize, want)
	}
}

func TestArrowKeysHaveExtendedFlag(t *testing.T) {
	arrows := map[string]bool{
		"up": true, "down": true, "left": true, "right": true,
	}
	for name, spec := range KeyTable {
		wantExt := arrows[name]
		if spec.Extended != wantExt {
			t.Errorf("key %q: Extended=%v, want %v", name, spec.Extended, wantExt)
		}
	}
}
