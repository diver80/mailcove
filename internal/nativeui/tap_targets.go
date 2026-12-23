package nativeui

import "github.com/egoist/mygo/style"

// tapStyle returns a text button's style: the given compact attrs on desktops, a 44pt touch
// target in the phone layout (mygo's Button/PrimaryButton and iconLabelBtn have no phone
// minimum of their own). Append it after a button's own Style so it wins.
func tapStyle(desktop ...style.Attr) []style.Attr {
	if phoneTouchTargets() {
		return []style.Attr{style.MinHeight(44), style.Padding(8, 14)}
	}
	return desktop
}
