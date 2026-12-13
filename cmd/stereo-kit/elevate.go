package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"stereo-kit/internal/app"
	"stereo-kit/internal/audio"
	"stereo-kit/internal/comthread"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/voicemeeter"
)

type elevatedResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// tryRunElevatedCommand handles SEC-11 elevated CLI invocations BEFORE acquiring
// the single-instance mutex. It NEVER reads/writes HKCU, %LOCALAPPDATA%, or Documents.
func tryRunElevatedCommand() (bool, int) {
	args := os.Args[1:]
	if len(args) == 0 {
		return false, 0
	}

	switch args[0] {
	case app.ElevatedAudioFlag:
		if len(args) < 2 {
			writeElevatedResult(errors.New("missing audio batch argument"))
			return true, int(app.ElevatedExitInvalidArgs)
		}
		err, code := handleElevatedAudioBatch(args[1])
		if err != nil {
			writeElevatedResult(err)
			return true, code
		}
		writeElevatedResult(nil)
		return true, 0

	case app.ElevatedDriverFlag:
		if len(args) < 4 {
			writeElevatedResult(errors.New("missing driver install arguments"))
			return true, int(app.ElevatedExitInvalidArgs)
		}
		err := driver.RunProtectedElevatedInstall(driver.Win32Verifier{}, driver.DriverID(args[1]), args[2], args[3])
		if err != nil {
			writeElevatedResult(err)
			return true, int(app.ElevatedExitDriverFailed)
		}
		writeElevatedResult(nil)
		return true, 0

	default:
		return false, 0
	}
}

func handleElevatedAudioBatch(encoded string) (error, int) {
	batch, err := app.DecodeAudioPolicyBatch(encoded)
	if err != nil {
		return fmt.Errorf("decode batch: %w", err), int(app.ElevatedExitInvalidArgs)
	}

	mta, err := comthread.NewMTA()
	if err != nil {
		return err, int(app.ElevatedExitAudioFailed)
	}
	defer mta.Close()

	ca := &audio.Win32CoreAudio{MTA: mta}

	var allEndpoints []audio.Endpoint
	loadAllEndpoints := func() ([]audio.Endpoint, error) {
		if allEndpoints != nil {
			return allEndpoints, nil
		}
		renders, err := ca.ListEndpoints(audio.FlowRender, true)
		if err != nil {
			return nil, err
		}
		captures, err := ca.ListEndpoints(audio.FlowCapture, true)
		if err != nil {
			return nil, err
		}
		allEndpoints = append(renders, captures...)
		return allEndpoints, nil
	}

	if len(batch.DisableEndpointIDs) > 0 {
		// Independently verify no Potato process is running (SEC-11: do not trust caller or HKCU).
		potatoProcs, perr := voicemeeter.FindSessionProcessesByNames("voicemeeter8.exe", "voicemeeter8x64.exe")
		if perr != nil {
			return fmt.Errorf("elevated potato process check failed: %w", perr), int(app.ElevatedExitPotatoBlocked)
		}
		if len(potatoProcs) > 0 {
			return errors.New("elevated check blocked: VoiceMeeter Potato is running"), int(app.ElevatedExitPotatoBlocked)
		}

		all, err := loadAllEndpoints()
		if err != nil {
			return err, int(app.ElevatedExitAudioFailed)
		}
		targets, err := audio.ValidateDisableIDs(all, batch.DisableEndpointIDs)
		if err != nil {
			return err, int(app.ElevatedExitWhitelistBlocked)
		}
		for _, ep := range targets {
			if err := ca.SetEndpointVisibility(ep.ID, false); err != nil {
				return err, int(app.ElevatedExitAudioFailed)
			}
		}
	}

	if len(batch.RestoreEndpointIDs) > 0 {
		all, err := loadAllEndpoints()
		if err != nil {
			return err, int(app.ElevatedExitAudioFailed)
		}
		targets, err := audio.ValidateDisableIDs(all, batch.RestoreEndpointIDs)
		if err != nil {
			return err, int(app.ElevatedExitWhitelistBlocked)
		}
		for _, ep := range targets {
			if err := ca.SetEndpointVisibility(ep.ID, true); err != nil {
				return err, int(app.ElevatedExitAudioFailed)
			}
		}
	}

	if len(batch.ExclusiveChanges) > 0 {
		renders, err := ca.ListEndpoints(audio.FlowRender, false)
		if err != nil {
			return err, int(app.ElevatedExitAudioFailed)
		}
		for _, ch := range batch.ExclusiveChanges {
			target, err := audio.ValidatePhysicalPlaybackTarget(renders, ch.EndpointID)
			if err != nil {
				return err, int(app.ElevatedExitWhitelistBlocked)
			}
			if err := ca.SetExclusiveMode(target.ID, ch.AllowExclusive, ch.ExclusivePriority); err != nil {
				return err, int(app.ElevatedExitAudioFailed)
			}
		}
	}

	return nil, 0
}

func writeElevatedResult(err error) {
	res := elevatedResult{OK: err == nil}
	if err != nil {
		res.Error = err.Error()
	}
	b, _ := json.Marshal(res)
	_, _ = fmt.Fprintln(os.Stdout, string(b))
}

func exitProcess(code int) {
	os.Exit(code)
}
