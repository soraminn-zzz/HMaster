package macro

// InputSender abstracts OS-level key and mouse button press/release operations.
type InputSender interface {
	Down(in Input) error
	Up(in Input) error
}

// KeyStateReader abstracts global physical key state polling (e.g., emergency stop key).
type KeyStateReader interface {
	IsKeyDown(vk uint16) bool
}

// TargetInspector reports OS-level facts about the foreground window and the
// window that would actually receive a given input (e.g., cursor-under for mouse).
type TargetInspector interface {
	Foreground() WindowInfo
	Destination(in Input) WindowInfo
}
