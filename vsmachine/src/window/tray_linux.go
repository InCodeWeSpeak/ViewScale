package window

// Only Windows has a notification area to draw in.
func RunTrayOnly(link string) {}

// FollowTrays and DropTrays are Windows': a tray in every other session.
func FollowTrays(string) {}
func DropTrays()              {}
