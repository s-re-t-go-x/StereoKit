package main

import (
	"errors"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"stereo-kit/internal/app"
	"stereo-kit/internal/audio"
	"stereo-kit/internal/comthread"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/shortcut"
	"stereo-kit/internal/startup"
	stereoUI "stereo-kit/internal/ui"
	"stereo-kit/internal/voicemeeter"
)

func main() {
	if handled, code := tryRunElevatedCommand(); handled {
		exitProcess(code)
	}

	mutexName, _ := windows.UTF16PtrFromString(`Local\StereoKit_SingleInstance_v1`)
	mutexHandle, err := windows.CreateMutex(nil, false, mutexName)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return
		}
	}
	if mutexHandle != 0 {
		defer windows.CloseHandle(mutexHandle)
	}

	paths, err := filesafety.ResolvePaths()
	if err != nil {
		log.Fatalf("resolve paths: %v", err)
	}

	mta, err := comthread.NewMTA()
	if err != nil {
		log.Fatalf("init MTA COM thread: %v", err)
	}
	sta, err := comthread.NewSTA()
	if err != nil {
		mta.Close()
		log.Fatalf("init STA COM thread: %v", err)
	}

	coreAudio := &audio.Win32CoreAudio{MTA: mta}
	shellLinks := &shortcut.Win32ShellLink{STA: sta}
	startupMgr := startup.NewWin32Manager(shellLinks, shellLinks)
	appRouter := &audio.WinRTAppAudioRouter{
		MTA: mta,
		FindRunningPIDs: func(normExe string) []uint32 {
			matches, merr := voicemeeter.FindSessionProcessesByNormalizedExe(normExe)
			if merr != nil || len(matches) == 0 {
				return nil
			}
			pidSet := make(map[uint32]struct{}, len(matches))
			for _, m := range matches {
				pidSet[m.PID] = struct{}{}
			}
			roots := make([]uint32, 0, len(matches))
			children := make([]uint32, 0, len(matches))
			for _, m := range matches {
				if _, isChild := pidSet[m.ParentPID]; !isChild {
					roots = append(roots, m.PID)
				} else {
					children = append(children, m.PID)
				}
			}
			return append(roots, children...)
		},
	}
	vmRemote := voicemeeter.NewRemote64("")

	coord := app.NewCoordinator(app.Deps{
		Paths:    paths,
		Enum:     coreAudio,
		Policy:   coreAudio,
		Router:   appRouter,
		Remote:   vmRemote,
		Registry: voicemeeter.Win32RegistryWriter{},
		Startup:  startupMgr,
		Links:    shellLinks,
		Verifier: driver.Win32Verifier{},
	})

	uiState := stereoUI.NewUIState(coord)

	mygo.App.OnQuit(func() {
		vmRemote.Logout()
		sta.Close()
		mta.Close()
	})

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "立体音配置助手",
			Width:           1000,
			Height:          700,
			MinWidth:        860,
			MinHeight:       600,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  38,
			StateKey:        "main",
			BackgroundColor: "light-dark(#F3F5F8, #14181F)",
			Content:         ui.View(uiState.View),
		})
		uiState.AttachWindow(win)
		if iconPNG, err := stereoUI.AppIconPNG(256); err == nil {
			_ = win.SetIcon(iconPNG)
		}
		go coord.Refresh()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
