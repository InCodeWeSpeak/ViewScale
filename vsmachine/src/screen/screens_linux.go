package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// Choosing a screen is a Windows thing for now: the capture on every other
// platform is the whole display and there is nothing to pick between.
func Monitors() []wire.ScreenInfo { return []wire.ScreenInfo{{Name: "This screen", Primary: true}} }

func ChosenScreen() string { return "" }

func ChooseScreen(string) {}
