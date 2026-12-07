package main

import (
	"flag"
	"log"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
)

func main() {
	darkFlag := flag.Bool("dark", false, "以深色模式启动")
	flag.Parse()

	model := NewMailModel()
	model.onThemeChange = func(dark bool) {
		if dark {
			mygo.Theme.SetSource(mygo.ThemeDark)
		} else {
			mygo.Theme.SetSource(mygo.ThemeLight)
		}
	}
	if *darkFlag {
		model.darkMode.Set(true)
		mygo.Theme.SetSource(mygo.ThemeDark)
	} else {
		mygo.Theme.SetSource(mygo.ThemeLight)
	}

	mygo.App.SetName("Plume")
	mygo.App.OnReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:         "Plume",
			Width:         1440,
			Height:        900,
			MinWidth:      1060,
			MinHeight:     680,
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content:       ui.View(buildAppView(model)),
		})
		win.Show()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
