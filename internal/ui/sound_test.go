package ui

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

func TestSoundSynthesizeForTestAndMutedPlay(t *testing.T) {
	prev := audioMutedForTest
	audioMutedForTest = true
	defer func() { audioMutedForTest = prev }()

	eng := NewSoundEngine()
	start := time.Now()
	clips := eng.SynthesizeForTest()
	initElapsed := time.Since(start)
	t.Logf("SoundEngine synthesis elapsed: %v (clips=%d)", initElapsed, len(clips))

	expectedKeys := []string{
		"ignitionFwd",
		"ignitionRev",
		"settleBlackHole",
		"settleRestored",
		"cmdVCatchDirect",
		"cmdVCatchDispatch",
		"cancelDecide",
		"emptyReject",
		"spacePress",
		"spaceRelease",
	}
	for i := 0; i < 8; i++ {
		expectedKeys = append(expectedKeys,
			fmt.Sprintf("detach_%d", i),
			fmt.Sprintf("swallow_%d", i),
			fmt.Sprintf("eject_%d", i),
			fmt.Sprintf("snap_%d", i),
		)
	}

	for _, key := range expectedKeys {
		samples, ok := clips[key]
		if !ok {
			t.Fatalf("missing synthesized clip %q", key)
		}
		if len(samples) == 0 || len(samples)%2 != 0 {
			t.Fatalf("clip %q has invalid stereo length %d", key, len(samples))
		}
		var sumSq float64
		for idx, s := range samples {
			v := float64(s)
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("clip %q sample[%d] is not finite: %v", key, idx, s)
			}
			if v < -1.05 || v > 1.05 {
				t.Fatalf("clip %q sample[%d] = %v out of [-1.05, 1.05]", key, idx, s)
			}
			sumSq += v * v
		}
		rms := math.Sqrt(sumSq / float64(len(samples)))
		if rms <= 0.001 {
			t.Fatalf("clip %q has unexpectedly low RMS energy: %v", key, rms)
		}
	}

	// Verify determinism across repeated SynthesizeForTest calls.
	clips2 := eng.SynthesizeForTest()
	if len(clips2["swallow_0"]) != len(clips["swallow_0"]) {
		t.Fatalf("non-deterministic length for swallow_0")
	}
	for i := range clips["swallow_0"] {
		if clips["swallow_0"][i] != clips2["swallow_0"][i] {
			t.Fatalf("non-deterministic sample at swallow_0[%d]", i)
		}
	}

	// Verify settleBlackHole begins with the 25ms dramatic inhale pause.
	pauseSamples := int(math.Floor(0.024*float64(synthSampleRate))) * synthChannels
	bh := clips["settleBlackHole"]
	for i := 0; i < pauseSamples; i++ {
		if bh[i] != 0 {
			t.Fatalf("expected silence during 25ms inhale pause at sample %d, got %v", i, bh[i])
		}
	}

	// Verify nil receiver and muted Play methods never panic and are concurrency-safe.
	var nilEng *SoundEngine
	nilEng.PlayIgnition(false)
	nilEng.PlayDetach(0, -0.5)
	nilEng.PlayHorizon(0, false, 0)
	nilEng.PlaySnapBack(0, 0.5)
	nilEng.PlaySettle(true)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			eng.PlayIgnition(id%2 == 1)
			eng.PlayDetach(id-2, float32(id)*0.5-0.75)
			eng.PlayHorizon(id+8, id%2 == 0, float32(math.NaN()))
			eng.PlaySnapBack(id, 1.5)
			eng.PlaySettle(id%2 == 0)
		}(g)
	}
	wg.Wait()
}
