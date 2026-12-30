package ui

import (
	"fmt"
	"math"
	"sync"

	"github.com/egoist/mygo/audio"
)

// audioMutedForTest suppresses speaker output during headless unit tests.
var audioMutedForTest bool

const (
	synthSampleRate = 44100
	synthChannels   = 2
	synthClipCount  = 8
)

var (
	bhScaleNotes = [synthClipCount]float64{261.63, 293.66, 329.63, 392.00, 440.00, 523.25, 587.33, 659.25}
	cmaj9Notes   = [5]float64{523.25, 659.25, 783.99, 987.77, 1174.66}
	tanhDrive25  = math.Tanh(2.5)
)

// SoundEngine synthesizes and plays the OneDrop "星环连击" (crystal-combo)
// spatial black-hole audio suite via pure-Go stereo 44.1kHz PCM buffers.
type SoundEngine struct {
	once sync.Once

	ignitionFwd       *audio.Sound
	ignitionRev       *audio.Sound
	detach            [synthClipCount]*audio.Sound
	swallow           [synthClipCount]*audio.Sound
	eject             [synthClipCount]*audio.Sound
	snap              [synthClipCount]*audio.Sound
	settleBlackHole   *audio.Sound
	settleRestored    *audio.Sound
	cmdVCatchDirect   *audio.Sound
	cmdVCatchDispatch *audio.Sound
	cancelDecide      *audio.Sound
	emptyReject       *audio.Sound
	spacePress        *audio.Sound
	spaceRelease      *audio.Sound

	raw map[string][]float32
}

// NewSoundEngine creates a lazily initialized SoundEngine.
func NewSoundEngine() *SoundEngine {
	return &SoundEngine{}
}

func (e *SoundEngine) ensureInit() {
	e.once.Do(func() {
		raw := synthesizeCrystalComboSuite()
		e.raw = raw

		e.ignitionFwd = audio.NewSound(synthSampleRate, synthChannels, raw["ignitionFwd"])
		e.ignitionRev = audio.NewSound(synthSampleRate, synthChannels, raw["ignitionRev"])
		for i := 0; i < synthClipCount; i++ {
			e.detach[i] = audio.NewSound(synthSampleRate, synthChannels, raw[fmt.Sprintf("detach_%d", i)])
			e.swallow[i] = audio.NewSound(synthSampleRate, synthChannels, raw[fmt.Sprintf("swallow_%d", i)])
			e.eject[i] = audio.NewSound(synthSampleRate, synthChannels, raw[fmt.Sprintf("eject_%d", i)])
			e.snap[i] = audio.NewSound(synthSampleRate, synthChannels, raw[fmt.Sprintf("snap_%d", i)])
		}
		e.settleBlackHole = audio.NewSound(synthSampleRate, synthChannels, raw["settleBlackHole"])
		e.settleRestored = audio.NewSound(synthSampleRate, synthChannels, raw["settleRestored"])
		e.cmdVCatchDirect = audio.NewSound(synthSampleRate, synthChannels, raw["cmdVCatchDirect"])
		e.cmdVCatchDispatch = audio.NewSound(synthSampleRate, synthChannels, raw["cmdVCatchDispatch"])
		e.cancelDecide = audio.NewSound(synthSampleRate, synthChannels, raw["cancelDecide"])
		e.emptyReject = audio.NewSound(synthSampleRate, synthChannels, raw["emptyReject"])
		e.spacePress = audio.NewSound(synthSampleRate, synthChannels, raw["spacePress"])
		e.spaceRelease = audio.NewSound(synthSampleRate, synthChannels, raw["spaceRelease"])
	})
}

// PlayIgnition plays the black-hole ignition drop (forward) or Tenet reverse-breath (reverse).
func (e *SoundEngine) PlayIgnition(reverse bool) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	if reverse {
		e.ignitionRev.Play()
		return
	}
	e.ignitionFwd.Play()
}

// PlayDetach plays the stereo-panned vacuum pull sweep when a card detaches from orbit.
func (e *SoundEngine) PlayDetach(seqIdx int, pan float32) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	p := e.detach[normSeq(seqIdx)].NewPlayer()
	p.SetPan(clampPan(pan))
	p.Play()
}

// PlayHorizon plays either the forward event-horizon swallow combo or the reverse ejection blast.
func (e *SoundEngine) PlayHorizon(seqIdx int, reverse bool, pan float32) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	idx := normSeq(seqIdx)
	if reverse {
		p := e.eject[idx].NewPlayer()
		p.SetPan(clampPan(pan) * 0.8)
		p.Play()
		return
	}
	e.swallow[idx].Play()
}

// PlaySnapBack plays the crisp magnetic detent click-lock when a card lands back in orbit.
func (e *SoundEngine) PlaySnapBack(seqIdx int, pan float32) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	p := e.snap[normSeq(seqIdx)].NewPlayer()
	p.SetPan(clampPan(pan) * 0.85)
	p.Play()
}

// PlaySettle plays the 8/8 singularity bass-drop lock or the 0/8 Cmaj9 restored crystal roll.
func (e *SoundEngine) PlaySettle(restored bool) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	if restored {
		e.settleRestored.Play()
		return
	}
	e.settleBlackHole.Play()
}

// PlayCmdVCatch plays the inward gravitational suction sweep + crystalline lock chime on Cmd+V hit.
func (e *SoundEngine) PlayCmdVCatch(direct bool) {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	if direct {
		e.cmdVCatchDirect.Play()
		return
	}
	e.cmdVCatchDispatch.Play()
}

// PlayCancelDecide plays the gentle reverse air-release tone when canceling Smart Dispatch.
func (e *SoundEngine) PlayCancelDecide() {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	e.cancelDecide.Play()
}

// PlayEmptyReject plays a soft damped low thud when Cmd+V hits an empty clipboard.
func (e *SoundEngine) PlayEmptyReject() {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	e.emptyReject.Play()
}

// PlaySpacePress plays a crisp damped mechanical detent click when pressing Space on the sphere/pearl.
func (e *SoundEngine) PlaySpacePress() {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	e.spacePress.Play()
}

// PlaySpaceRelease plays a light crystalline harmonic rebound as Whisper input opens.
func (e *SoundEngine) PlaySpaceRelease() {
	if e == nil || audioMutedForTest {
		return
	}
	e.ensureInit()
	e.spaceRelease.Play()
}

// SynthesizeForTest initializes all clips without opening speaker output and returns
// copies of the raw interleaved stereo float32 PCM buffers for deterministic testing.
func (e *SoundEngine) SynthesizeForTest() map[string][]float32 {
	if e == nil {
		return nil
	}
	e.ensureInit()
	out := make(map[string][]float32, len(e.raw))
	for k, v := range e.raw {
		cp := make([]float32, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

func normSeq(seqIdx int) int {
	idx := seqIdx % synthClipCount
	if idx < 0 {
		idx += synthClipCount
	}
	return idx
}

func clampPan(pan float32) float64 {
	v := float64(pan)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < -1 {
		return -1
	}
	if v > 1 {
		return 1
	}
	return v
}

const softClipLUTN = 2048

var softClipCurve = func() [softClipLUTN + 1]float64 {
	var lut [softClipLUTN + 1]float64
	for i := range lut {
		x := (float64(i)/float64(softClipLUTN))*4.0 - 2.0
		lut[i] = math.Tanh(x*2.5) / tanhDrive25
	}
	return lut
}()

func softClip(x float64) float64 {
	if x <= -2.0 {
		return softClipCurve[0]
	}
	if x >= 2.0 {
		return softClipCurve[softClipLUTN]
	}
	pos := (x + 2.0) * (float64(softClipLUTN) / 4.0)
	idx := int(pos)
	frac := pos - float64(idx)
	v0 := softClipCurve[idx]
	return v0 + (softClipCurve[idx+1]-v0)*frac
}

// prng implements a fast deterministic xorshift64* generator for procedural noise.
type prng uint64

func (r *prng) nextFloat() float64 {
	x := uint64(*r)
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	*r = prng(x)
	u := (x * 0x2545F4914F6CDD1D) >> 11
	return float64(u)*(1.0/float64(uint64(1)<<53))*2.0 - 1.0
}

type biquadBP struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func (f *biquadBP) setBandpass(freq, q float64) {
	if freq < 20 {
		freq = 20
	}
	maxF := float64(synthSampleRate) * 0.45
	if freq > maxF {
		freq = maxF
	}
	w0 := 2.0 * math.Pi * freq / float64(synthSampleRate)
	sinW := math.Sin(w0)
	cosW := math.Cos(w0)
	alpha := sinW / (2.0 * q)
	a0 := 1.0 + alpha
	invA0 := 1.0 / a0
	f.b0 = alpha * invA0
	f.b1 = 0
	f.b2 = -alpha * invA0
	f.a1 = (-2.0 * cosW) * invA0
	f.a2 = (1.0 - alpha) * invA0
}

func (f *biquadBP) process(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

// darkComb is a lowpass-damped comb filter for the obsidian stereo hall reverb.
type darkComb struct {
	buf      []float64
	idx      int
	feedback float64
	damp     float64
	lp       float64
}

func newDarkComb(delay int, feedback, damp float64) darkComb {
	return darkComb{
		buf:      make([]float64, delay),
		feedback: feedback,
		damp:     damp,
	}
}

func (c *darkComb) reset() {
	clear(c.buf)
	c.idx = 0
	c.lp = 0
}

func (c *darkComb) process(x float64) float64 {
	out := c.buf[c.idx]
	c.lp = out*(1.0-c.damp) + c.lp*c.damp
	c.buf[c.idx] = x + c.lp*c.feedback
	c.idx++
	if c.idx == len(c.buf) {
		c.idx = 0
	}
	return out
}

type allpass struct {
	buf []float64
	idx int
}

func newAllpass(delay int) allpass {
	return allpass{buf: make([]float64, delay)}
}

func (a *allpass) reset() {
	clear(a.buf)
	a.idx = 0
}

func (a *allpass) process(x float64) float64 {
	bufOut := a.buf[a.idx]
	y := -x + bufOut
	a.buf[a.idx] = x + bufOut*0.5
	a.idx++
	if a.idx == len(a.buf) {
		a.idx = 0
	}
	return y
}

// obsidianReverb is a reusable pure-Go stereo Schroeder reverb tuned for a dark hall tail.
type obsidianReverb struct {
	combL [4]darkComb
	combR [4]darkComb
	apL   [2]allpass
	apR   [2]allpass
}

func newObsidianReverb() *obsidianReverb {
	delaysL := [4]int{1321, 1559, 1789, 2017}
	delaysR := [4]int{1367, 1607, 1831, 2069}
	apDelaysL := [2]int{223, 79}
	apDelaysR := [2]int{241, 89}

	r := &obsidianReverb{}
	for i := 0; i < 4; i++ {
		r.combL[i] = newDarkComb(delaysL[i], 0.77, 0.58)
		r.combR[i] = newDarkComb(delaysR[i], 0.77, 0.58)
	}
	for i := 0; i < 2; i++ {
		r.apL[i] = newAllpass(apDelaysL[i])
		r.apR[i] = newAllpass(apDelaysR[i])
	}
	return r
}

func (r *obsidianReverb) reset() {
	for i := range r.combL {
		r.combL[i].reset()
		r.combR[i].reset()
	}
	for i := range r.apL {
		r.apL[i].reset()
		r.apR[i].reset()
	}
}

func (r *obsidianReverb) processStereo(inL, inR float64) (float64, float64) {
	mono := (inL + inR) * 0.5
	// Cross-coupled stereo input preserves subtle spatial stereo cues inside the hall.
	feedL := mono*0.65 + inL*0.35
	feedR := mono*0.65 + inR*0.35

	var accL, accR float64
	for i := 0; i < 4; i++ {
		accL += r.combL[i].process(feedL)
		accR += r.combR[i].process(feedR)
	}
	outL := accL * 0.25
	outR := accR * 0.25
	for i := 0; i < 2; i++ {
		outL = r.apL[i].process(outL)
		outR = r.apR[i].process(outR)
	}
	return outL, outR
}

const sineLUTN = 2048

var sineLUT = func() [sineLUTN + 1]float64 {
	var lut [sineLUTN + 1]float64
	for i := range lut {
		lut[i] = math.Sin(2.0 * math.Pi * float64(i) / float64(sineLUTN))
	}
	return lut
}()

func fastSin(cycles float64) float64 {
	p := cycles - float64(int(cycles))
	pos := p * float64(sineLUTN)
	idx := int(pos)
	frac := pos - float64(idx)
	v0 := sineLUT[idx]
	return v0 + (sineLUT[idx+1]-v0)*frac
}

func triWave(phase float64) float64 {
	// phase >= 0
	p := phase - float64(int(phase))
	if p < 0.25 {
		return 4.0 * p
	}
	if p < 0.75 {
		return 2.0 - 4.0*p
	}
	return 4.0*p - 4.0
}

func panGains(pan float64) (float64, float64) {
	// Equal-power stereo pan law for pan in [-1, 1].
	angle := (pan + 1.0) * 0.25 * math.Pi
	return math.Cos(angle), math.Sin(angle)
}

func makeNoisePair(seed uint64, frames int) ([]float64, []float64) {
	rng := prng(seed | 1)
	pink := make([]float64, frames)
	air := make([]float64, frames)
	var b0, b1, b2, b3, hp float64
	for i := 0; i < frames; i++ {
		w := rng.nextFloat()
		b0 = 0.997*b0 + w*0.029
		b1 = 0.985*b1 + w*0.036
		b2 = 0.950*b2 + w*0.052
		b3 = 0.860*b3 + w*0.075
		p := (b0 + b1 + b2 + b3 + w*0.035) * 1.45
		if p > 1 {
			p = 1
		} else if p < -1 {
			p = -1
		}
		pink[i] = p
		hp = hp*0.45 + w*0.55
		air[i] = hp
	}
	return pink, air
}

type synthScratch struct {
	dryL, dryR, wetL, wetR, outL, outR []float64
}

func newSynthScratch(maxFrames int) *synthScratch {
	return &synthScratch{
		dryL: make([]float64, maxFrames),
		dryR: make([]float64, maxFrames),
		wetL: make([]float64, maxFrames),
		wetR: make([]float64, maxFrames),
		outL: make([]float64, maxFrames),
		outR: make([]float64, maxFrames),
	}
}

func (s *synthScratch) slice(n int) (dryL, dryR, wetL, wetR []float64) {
	dryL, dryR = s.dryL[:n], s.dryR[:n]
	wetL, wetR = s.wetL[:n], s.wetR[:n]
	clear(dryL)
	clear(dryR)
	clear(wetL)
	clear(wetR)
	return dryL, dryR, wetL, wetR
}

// masterAndFinalize applies stereo obsidian hall reverb, warm soft-clipping,
// a gentle peak limiter, and end-fade into an interleaved stereo float32 buffer.
func masterAndFinalize(rev *obsidianReverb, sc *synthScratch, n int, wetMix float64) []float32 {
	rev.reset()
	dryL, dryR := sc.dryL[:n], sc.dryR[:n]
	wetL, wetR := sc.wetL[:n], sc.wetR[:n]
	outL, outR := sc.outL[:n], sc.outR[:n]
	var peak float64

	fadeFrames := synthSampleRate / 100 // 10ms tail fade to guarantee click-free silence at buffer end
	if fadeFrames > n/4 {
		fadeFrames = n / 4
	}

	for i := 0; i < n; i++ {
		rvL, rvR := rev.processStereo(wetL[i], wetR[i])
		l := (dryL[i] + rvL*wetMix) * 0.94
		r := (dryR[i] + rvR*wetMix) * 0.94

		// Soft-clip headroom safety before final peak check.
		l = softClip(l * 0.88)
		r = softClip(r * 0.88)

		if fadeFrames > 0 && i >= n-fadeFrames {
			taper := float64(n-1-i) / float64(fadeFrames)
			l *= taper
			r *= taper
		}
		if a := math.Abs(l); a > peak {
			peak = a
		}
		if a := math.Abs(r); a > peak {
			peak = a
		}
		outL[i] = l
		outR[i] = r
	}

	scale := 1.0
	if peak > 0.96 {
		scale = 0.96 / peak
	}

	pcm := make([]float32, n*synthChannels)
	for i := 0; i < n; i++ {
		pcm[i*2] = float32(outL[i] * scale)
		pcm[i*2+1] = float32(outR[i] * scale)
	}
	return pcm
}

func synthesizeCrystalComboSuite() map[string][]float32 {
	// Shared 2.0s deterministic noise beds (matches spec wind & turbulent air textures).
	noiseFrames := int(synthSampleRate * 2.0)
	pinkNoise, airNoise := makeNoisePair(0x5A17C0DE20261211, noiseFrames)

	var (
		ignFwd, ignRev    []float32
		settleBH, settleR []float32
		catchDirect       []float32
		catchDispatch     []float32
		cancelDecideClip  []float32
		emptyRejectClip   []float32
		spacePressClip    []float32
		spaceReleaseClip  []float32
		detachClips       [synthClipCount][]float32
		swallowClips      [synthClipCount][]float32
		ejectClips        [synthClipCount][]float32
		snapClips         [synthClipCount][]float32
	)

	var wg sync.WaitGroup
	wg.Add(7)
	go func() {
		defer wg.Done()
		rev := newObsidianReverb()
		sc := newSynthScratch(int(synthSampleRate * 1.0))
		ignFwd = synthIgnitionFwd(rev, sc, pinkNoise)
		ignRev = synthIgnitionRev(rev, sc, airNoise)
	}()
	go func() {
		defer wg.Done()
		rev := newObsidianReverb()
		sc := newSynthScratch(int(synthSampleRate * 1.7))
		settleBH = synthSettleBlackHole(rev, sc)
		settleR = synthSettleRestored(rev, sc)
	}()
	go func() {
		defer wg.Done()
		rev := newObsidianReverb()
		sc := newSynthScratch(int(synthSampleRate * 0.45))
		catchDirect = synthCmdVCatch(rev, sc, true)
		catchDispatch = synthCmdVCatch(rev, sc, false)
		cancelDecideClip = synthCancelDecide(rev, sc)
		emptyRejectClip = synthEmptyReject(rev, sc)
		spacePressClip = synthSpacePress(rev, sc)
		spaceReleaseClip = synthSpaceRelease(rev, sc)
	}()
	for w := 0; w < 4; w++ {
		start := w * 2
		end := start + 2
		go func(lo, hi int) {
			defer wg.Done()
			rev := newObsidianReverb()
			sc := newSynthScratch(int(synthSampleRate * 0.85))
			for i := lo; i < hi; i++ {
				detachClips[i] = synthDetach(rev, sc, pinkNoise, i)
				swallowClips[i] = synthSwallow(rev, sc, i)
				ejectClips[i] = synthEject(rev, sc, pinkNoise, i)
				snapClips[i] = synthSnap(rev, sc, i)
			}
		}(start, end)
	}
	wg.Wait()

	clips := make(map[string][]float32, 36)
	clips["ignitionFwd"] = ignFwd
	clips["ignitionRev"] = ignRev
	for i := 0; i < synthClipCount; i++ {
		clips[fmt.Sprintf("detach_%d", i)] = detachClips[i]
		clips[fmt.Sprintf("swallow_%d", i)] = swallowClips[i]
		clips[fmt.Sprintf("eject_%d", i)] = ejectClips[i]
		clips[fmt.Sprintf("snap_%d", i)] = snapClips[i]
	}
	clips["settleBlackHole"] = settleBH
	clips["settleRestored"] = settleR
	clips["cmdVCatchDirect"] = catchDirect
	clips["cmdVCatchDispatch"] = catchDispatch
	clips["cancelDecide"] = cancelDecideClip
	clips["emptyReject"] = emptyRejectClip
	clips["spacePress"] = spacePressClip
	clips["spaceRelease"] = spaceReleaseClip
	return clips
}

func synthIgnitionFwd(rev *obsidianReverb, sc *synthScratch, pinkNoise []float64) []float32 {
	const durSec = 0.90
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var bpL, bpR biquadBP
	var subPhase float64
	sr := float64(synthSampleRate)
	noiseOff := int(0.05 * sr)
	nNoise := len(pinkNoise)

	bpStep8 := math.Pow(160.0/3000.0, 8.0/(0.34*sr))
	bpFreq := 3000.0
	bpStop := int(0.34 * sr)

	subMul := math.Pow(38.0/140.0, 1.0/(0.36*sr))
	subFreq := 140.0
	subStop := int(0.36 * sr)

	airAtk := int(0.025 * sr)
	airEnd := int(0.38 * sr)
	airDec := math.Pow(0.0002, 1.0/float64(airEnd-airAtk))

	subAtk := int(0.015 * sr)
	subEnd := int(0.40 * sr)
	subDec := math.Pow(0.0002, 1.0/float64(subEnd-subAtk))

	airEnv, subEnv := 0.0, 0.0
	for i := 0; i < n; i++ {
		if i%8 == 0 {
			bpL.setBandpass(bpFreq, 3.2)
			bpR.setBandpass(bpFreq*1.012, 3.2)
			if i < bpStop {
				bpFreq *= bpStep8
			} else {
				bpFreq = 160.0
			}
		}

		if i < airAtk {
			airEnv = 0.46 * float64(i) / float64(airAtk)
		} else if i < airEnd {
			if i == airAtk {
				airEnv = 0.46
			} else {
				airEnv *= airDec
			}
		} else {
			airEnv = 0
		}

		ns := pinkNoise[(noiseOff+i)%nNoise]
		airL := bpL.process(ns) * airEnv
		airR := bpR.process(pinkNoise[(noiseOff+i+311)%nNoise]) * airEnv

		subPhase += subFreq / sr
		if i < subStop {
			subFreq *= subMul
		} else {
			subFreq = 38.0
		}
		if i < subAtk {
			subEnv = 0.42 * float64(i) / float64(subAtk)
		} else if i < subEnd {
			if i == subAtk {
				subEnv = 0.42
			} else {
				subEnv *= subDec
			}
		} else {
			subEnv = 0
		}
		subSig := softClip(triWave(subPhase) * subEnv)

		dryL[i] = airL + subSig
		dryR[i] = airR + subSig
		wetL[i] = airL*0.85 + subSig*0.65
		wetR[i] = airR*0.85 + subSig*0.65
	}
	return masterAndFinalize(rev, sc, n, 0.32)
}

func synthIgnitionRev(rev *obsidianReverb, sc *synthScratch, airNoise []float64) []float32 {
	const durSec = 0.78
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var bpL, bpR biquadBP
	var subPhase float64
	sr := float64(synthSampleRate)
	noiseOff := int(0.50 * sr)
	nNoise := len(airNoise)

	bpStep8 := math.Pow(3800.0/190.0, 8.0/(0.24*sr))
	bpFreq := 190.0
	bpStop := int(0.24 * sr)

	subMul := math.Pow(165.0/38.0, 1.0/(0.24*sr))
	subFreq := 38.0
	subStop := int(0.24 * sr)

	peakIdx := int(0.22 * sr)
	cutIdx := int(0.26 * sr)
	crescMul := math.Pow(1.0/0.0005, 1.0/float64(peakIdx))
	envNorm := 0.0005

	for i := 0; i < n; i++ {
		if i%8 == 0 {
			bpL.setBandpass(bpFreq, 4.2)
			bpR.setBandpass(bpFreq*1.015, 4.2)
			if i < bpStop {
				bpFreq *= bpStep8
			} else {
				bpFreq = 3800.0
			}
		}

		var envScale float64
		if i <= peakIdx {
			envScale = envNorm
			envNorm *= crescMul
		} else if i < cutIdx {
			envScale = float64(cutIdx-i) / float64(cutIdx-peakIdx)
		}

		airL := bpL.process(airNoise[(noiseOff+i)%nNoise]) * (0.44 * envScale)
		airR := bpR.process(airNoise[(noiseOff+i+419)%nNoise]) * (0.44 * envScale)

		subPhase += subFreq / sr
		if i < subStop {
			subFreq *= subMul
		} else {
			subFreq = 165.0
		}
		subSig := softClip(triWave(subPhase) * (0.34 * envScale))

		dryL[i] = airL + subSig
		dryR[i] = airR + subSig
		wetL[i] = airL*0.9 + subSig*0.7
		wetR[i] = airR*0.9 + subSig*0.7
	}
	return masterAndFinalize(rev, sc, n, 0.32)
}

func synthDetach(rev *obsidianReverb, sc *synthScratch, pinkNoise []float64, seqIdx int) []float32 {
	const durSec = 0.72
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var bpL, bpR biquadBP
	sr := float64(synthSampleRate)
	noiseOff := int((float64(seqIdx) * 0.33) * sr)
	nNoise := len(pinkNoise)
	fStart := 2200.0 + float64(seqIdx)*85.0

	bpStep8 := math.Pow(280.0/fStart, 8.0/(0.34*sr))
	bpFreq := fStart
	bpStop := int(0.34 * sr)

	atkIdx := int(0.045 * sr)
	endIdx := int(0.36 * sr)
	decMul := math.Pow(0.0002, 1.0/float64(endIdx-atkIdx))
	env := 0.0

	for i := 0; i < n; i++ {
		if i%8 == 0 {
			bpL.setBandpass(bpFreq, 4.4)
			bpR.setBandpass(bpFreq*1.018, 4.4)
			if i < bpStop {
				bpFreq *= bpStep8
			} else {
				bpFreq = 280.0
			}
		}
		if i < atkIdx {
			env = 0.28 * float64(i) / float64(atkIdx)
		} else if i < endIdx {
			if i == atkIdx {
				env = 0.28
			} else {
				env *= decMul
			}
		} else {
			env = 0
		}
		sL := bpL.process(pinkNoise[(noiseOff+i)%nNoise]) * env
		sR := bpR.process(pinkNoise[(noiseOff+i+257)%nNoise]) * env

		dryL[i] = sL
		dryR[i] = sR
		wetL[i] = sL
		wetR[i] = sR
	}
	return masterAndFinalize(rev, sc, n, 0.30)
}

func synthSwallow(rev *obsidianReverb, sc *synthScratch, seqIdx int) []float32 {
	const durSec = 0.78
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	noteHz := bhScaleNotes[seqIdx]
	kickStart := 195.0 + float64(seqIdx)*10.0
	chimePeak := 0.16 + float64(seqIdx)*0.012

	var kickPhase, snapPhase, chimePhase1, chimePhase2 float64
	sr := float64(synthSampleRate)

	kickFreq := kickStart
	kickMul := math.Pow(42.0/kickStart, 1.0/(0.11*sr))
	kickStop := int(0.11 * sr)
	kickAtk := int(0.008 * sr)
	kickEnd := int(0.16 * sr)
	kickDec := math.Pow(0.0002, 1.0/float64(kickEnd-kickAtk))

	snapFreq := noteHz * 1.5
	snapMul := math.Pow(0.5/1.5, 1.0/(0.075*sr))
	snapStop := int(0.075 * sr)
	snapAtk := int(0.006 * sr)
	snapEnd := int(0.09 * sr)
	snapDec := math.Pow(0.0002, 1.0/float64(snapEnd-snapAtk))

	chimeAtk := int(0.012 * sr)
	chimeEnd := int(0.34 * sr)
	chimeDec := math.Pow(0.0002, 1.0/float64(chimeEnd-chimeAtk))

	dPhase1 := noteHz / sr
	dPhase2 := (noteHz * 2.004) / sr
	kickEnv, snapEnv, chimeEnv := 0.0, 0.0, 0.0

	for i := 0; i < n; i++ {
		// Layer A: Saturated sub-kick chest-punch (195+10*i -> 42Hz)
		kickPhase += kickFreq / sr
		if i < kickStop {
			kickFreq *= kickMul
		} else {
			kickFreq = 42.0
		}
		if i < kickAtk {
			kickEnv = 0.48 * float64(i) / float64(kickAtk)
		} else if i < kickEnd {
			if i == kickAtk {
				kickEnv = 0.48
			} else {
				kickEnv *= kickDec
			}
		} else {
			kickEnv = 0
		}
		kickSig := softClip(triWave(kickPhase) * kickEnv)

		// Layer B: Tactile gulp snap (noteHz*1.5 -> noteHz*0.5)
		snapPhase += snapFreq / sr
		if i < snapStop {
			snapFreq *= snapMul
		} else {
			snapFreq = noteHz * 0.5
		}
		if i < snapAtk {
			snapEnv = 0.21 * float64(i) / float64(snapAtk)
		} else if i < snapEnd {
			if i == snapAtk {
				snapEnv = 0.21
			} else {
				snapEnv *= snapDec
			}
		} else {
			snapEnv = 0
		}
		snapSig := fastSin(snapPhase) * snapEnv

		// Layer C: Rising C-pentatonic dual-harmonic crystal combo (fundamental + 2.004x shimmer)
		chimePhase1 += dPhase1
		chimePhase2 += dPhase2
		if i < chimeAtk {
			chimeEnv = chimePeak * float64(i) / float64(chimeAtk)
		} else if i < chimeEnd {
			if i == chimeAtk {
				chimeEnv = chimePeak
			} else {
				chimeEnv *= chimeDec
			}
		} else {
			chimeEnv = 0
		}
		c1 := fastSin(chimePhase1)
		c2 := triWave(chimePhase2) * 0.24
		chimeL := (c1 + c2) * chimeEnv
		chimeR := (c1 + c2*0.92) * chimeEnv

		dryL[i] = kickSig + snapSig + chimeL
		dryR[i] = kickSig + snapSig + chimeR
		wetL[i] = chimeL
		wetR[i] = chimeR
	}
	return masterAndFinalize(rev, sc, n, 0.34)
}

func synthEject(rev *obsidianReverb, sc *synthScratch, pinkNoise []float64, seqIdx int) []float32 {
	const durSec = 0.62
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var bpL, bpR biquadBP
	var revPhase float64
	sr := float64(synthSampleRate)
	noiseOff := int((float64(seqIdx) * 0.31) * sr)
	nNoise := len(pinkNoise)
	oscPeakHz := 215.0 + float64(seqIdx)*12.0

	bpStep8 := math.Pow(3400.0/320.0, 8.0/(0.17*sr))
	bpFreq := 320.0
	bpStop := int(0.17 * sr)

	revMul := math.Pow(oscPeakHz/44.0, 1.0/(0.165*sr))
	revFreq := 44.0
	revStop := int(0.165 * sr)

	peakIdx := int(0.155 * sr)
	cutIdx := int(0.185 * sr)
	crescMul := math.Pow(1.0/0.0005, 1.0/float64(peakIdx))
	envNorm := 0.0005

	for i := 0; i < n; i++ {
		if i%8 == 0 {
			bpL.setBandpass(bpFreq, 4.8)
			bpR.setBandpass(bpFreq*1.015, 4.8)
			if i < bpStop {
				bpFreq *= bpStep8
			} else {
				bpFreq = 3400.0
			}
		}

		var envScale float64
		if i <= peakIdx {
			envScale = envNorm
			envNorm *= crescMul
		} else if i < cutIdx {
			envScale = float64(cutIdx-i) / float64(cutIdx-peakIdx)
		}

		airL := bpL.process(pinkNoise[(noiseOff+i)%nNoise]) * (0.42 * envScale)
		airR := bpR.process(pinkNoise[(noiseOff+i+337)%nNoise]) * (0.42 * envScale)

		revPhase += revFreq / sr
		if i < revStop {
			revFreq *= revMul
		} else {
			revFreq = oscPeakHz
		}
		oscSig := softClip(triWave(revPhase) * (0.38 * envScale))

		dryL[i] = airL + oscSig
		dryR[i] = airR + oscSig
		wetL[i] = airL + oscSig*0.45
		wetR[i] = airR + oscSig*0.45
	}
	return masterAndFinalize(rev, sc, n, 0.30)
}

func synthSnap(rev *obsidianReverb, sc *synthScratch, seqIdx int) []float32 {
	const durSec = 0.48
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	noteHz := bhScaleNotes[seqIdx] * 1.5
	var phase float64
	sr := float64(synthSampleRate)

	freq := noteHz * 1.4
	fMul := math.Pow(1.0/1.4, 1.0/(0.045*sr))
	fStop := int(0.045 * sr)
	atkIdx := int(0.004 * sr)
	endIdx := int(0.16 * sr)
	decMul := math.Pow(0.0002, 1.0/float64(endIdx-atkIdx))
	env := 0.0

	for i := 0; i < n; i++ {
		phase += freq / sr
		if i < fStop {
			freq *= fMul
		} else {
			freq = noteHz
		}
		if i < atkIdx {
			env = 0.22 * float64(i) / float64(atkIdx)
		} else if i < endIdx {
			if i == atkIdx {
				env = 0.22
			} else {
				env *= decMul
			}
		} else {
			env = 0
		}
		sig := fastSin(phase) * env
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig
		wetR[i] = sig
	}
	return masterAndFinalize(rev, sc, n, 0.28)
}

func synthSettleBlackHole(rev *obsidianReverb, sc *synthScratch) []float32 {
	const pauseSec = 0.025
	const durSec = 1.62
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var dropPhase float64
	var harmPhases [3]float64
	harmFreqs := [3]float64{65.41, 98.00, 196.00} // Dark C2 + G2 fifth + G3 silver bloom
	sr := float64(synthSampleRate)
	pauseFrames := int(pauseSec * sr)

	dropFreq := 110.0
	dropMul := math.Pow(36.7/110.0, 1.0/(0.45*sr))
	dropStop := int(0.45 * sr)
	dropAtk := int(0.012 * sr)
	dropEnd := int(1.20 * sr)
	dropDec := math.Pow(0.0002, 1.0/float64(dropEnd-dropAtk))

	harmAtk := int(0.035 * sr)
	harmEnd := int(1.25 * sr)
	harmDec := math.Pow(0.0002, 1.0/float64(harmEnd-harmAtk))
	dropEnv, harmEnvBase := 0.0, 0.0

	for i := pauseFrames; i < n; i++ {
		j := i - pauseFrames
		dropPhase += dropFreq / sr
		if j < dropStop {
			dropFreq *= dropMul
		} else {
			dropFreq = 36.7
		}
		if j < dropAtk {
			dropEnv = 0.54 * float64(j) / float64(dropAtk)
		} else if j < dropEnd {
			if j == dropAtk {
				dropEnv = 0.54
			} else {
				dropEnv *= dropDec
			}
		} else {
			dropEnv = 0
		}
		dropSig := softClip(triWave(dropPhase) * dropEnv)

		if j < harmAtk {
			harmEnvBase = float64(j) / float64(harmAtk)
		} else if j < harmEnd {
			if j == harmAtk {
				harmEnvBase = 1.0
			} else {
				harmEnvBase *= harmDec
			}
		} else {
			harmEnvBase = 0
		}

		var harmSig float64
		for h := 0; h < 3; h++ {
			harmPhases[h] += harmFreqs[h] / sr
			hEnv := harmEnvBase * (0.15 / (1.0 + float64(h)*0.35))
			if h == 0 {
				harmSig += fastSin(harmPhases[h]) * hEnv
			} else {
				harmSig += triWave(harmPhases[h]) * hEnv
			}
		}

		dryL[i] = dropSig + harmSig
		dryR[i] = dropSig + harmSig
		wetL[i] = dropSig*0.6 + harmSig
		wetR[i] = dropSig*0.6 + harmSig
	}
	return masterAndFinalize(rev, sc, n, 0.34)
}

func synthSettleRestored(rev *obsidianReverb, sc *synthScratch) []float32 {
	const durSec = 1.18
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)

	var phases [5]float64
	var shimmerPhases [5]float64
	var envs [5]float64
	var gL, gR [5]float64
	sr := float64(synthSampleRate)

	atkIdx := int(0.012 * sr)
	endIdx := int(0.62 * sr)
	decMul := math.Pow(0.0002, 1.0/float64(endIdx-atkIdx))

	var startFrames [5]int
	for k := range cmaj9Notes {
		startFrames[k] = int(float64(k) * 0.028 * sr)
		gL[k], gR[k] = panGains((float64(k) - 2.0) * 0.34)
	}

	for i := 0; i < n; i++ {
		var sumL, sumR float64
		for k, f := range cmaj9Notes {
			j := i - startFrames[k]
			if j < 0 || j >= endIdx {
				continue
			}
			phases[k] += f / sr
			shimmerPhases[k] += (f * 2.002) / sr
			if j < atkIdx {
				envs[k] = 0.13 * float64(j) / float64(atkIdx)
			} else if j == atkIdx {
				envs[k] = 0.13
			} else {
				envs[k] *= decMul
			}
			tone := (fastSin(phases[k]) + triWave(shimmerPhases[k])*0.12) * envs[k]
			sumL += tone * gL[k]
			sumR += tone * gR[k]
		}
		dryL[i] = sumL
		dryR[i] = sumR
		wetL[i] = sumL
		wetR[i] = sumR
	}
	return masterAndFinalize(rev, sc, n, 0.36)
}

func synthCmdVCatch(rev *obsidianReverb, sc *synthScratch, direct bool) []float32 {
	durSec := 0.32
	if direct {
		durSec = 0.28
	}
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)
	sr := float64(synthSampleRate)

	sweepF0, sweepF1 := 280.0, 660.0
	chimeF := 880.0
	if direct {
		sweepF0, sweepF1 = 360.0, 880.0
		chimeF = 1046.5
	}
	sweepEnd := int(0.16 * sr)
	sweepMul := math.Pow(sweepF1/sweepF0, 1.0/float64(sweepEnd))
	chimeStart := int(0.07 * sr)
	chimeDec := math.Pow(0.0005, 1.0/float64(n-chimeStart))

	var sPhase, cPhase float64
	f := sweepF0
	sEnv, cEnv := 0.0, 0.0
	for i := 0; i < n; i++ {
		var sig float64
		if i < sweepEnd {
			sPhase += f / sr
			f *= sweepMul
			p := float64(i) / float64(sweepEnd)
			sEnv = math.Sin(p*math.Pi) * 0.22
			sig += fastSin(sPhase) * sEnv
		}
		if i >= chimeStart {
			j := i - chimeStart
			cPhase += chimeF / sr
			if j < int(0.010*sr) {
				cEnv = 0.16 * float64(j) / (0.010 * sr)
			} else if j == int(0.010*sr) {
				cEnv = 0.16
			} else {
				cEnv *= chimeDec
			}
			sig += triWave(cPhase) * cEnv
		}
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig * 0.7
		wetR[i] = sig * 0.7
	}
	return masterAndFinalize(rev, sc, n, 0.28)
}

func synthCancelDecide(rev *obsidianReverb, sc *synthScratch) []float32 {
	const durSec = 0.20
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)
	sr := float64(synthSampleRate)

	freq := 520.0
	mul := math.Pow(210.0/520.0, 1.0/float64(n))
	atk := int(0.014 * sr)
	dec := math.Pow(0.0004, 1.0/float64(n-atk))
	var phase, env float64
	for i := 0; i < n; i++ {
		phase += freq / sr
		freq *= mul
		if i < atk {
			env = 0.18 * float64(i) / float64(atk)
		} else if i == atk {
			env = 0.18
		} else {
			env *= dec
		}
		sig := fastSin(phase) * env
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig * 0.55
		wetR[i] = sig * 0.55
	}
	return masterAndFinalize(rev, sc, n, 0.22)
}

func synthEmptyReject(rev *obsidianReverb, sc *synthScratch) []float32 {
	const durSec = 0.14
	n := int(synthSampleRate * durSec)
	dryL, dryR, wetL, wetR := sc.slice(n)
	sr := float64(synthSampleRate)

	freq := 165.0
	mul := math.Pow(105.0/165.0, 1.0/float64(n))
	atk := int(0.008 * sr)
	dec := math.Pow(0.0003, 1.0/float64(n-atk))
	var phase, env float64
	for i := 0; i < n; i++ {
		phase += freq / sr
		freq *= mul
		if i < atk {
			env = 0.20 * float64(i) / float64(atk)
		} else if i == atk {
			env = 0.20
		} else {
			env *= dec
		}
		sig := triWave(phase) * env
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig * 0.35
		wetR[i] = sig * 0.35
	}
	return masterAndFinalize(rev, sc, n, 0.14)
}

func synthSpacePress(rev *obsidianReverb, sc *synthScratch) []float32 {
	n := int(math.Round(float64(synthSampleRate) * 0.052))
	dryL, dryR, wetL, wetR := sc.slice(n)
	sr := float64(synthSampleRate)

	freq := 261.63
	mul := math.Pow(196.0/261.63, 1.0/float64(n))
	atk := int(0.004 * sr)
	dec := math.Pow(0.001, 1.0/float64(n-atk))
	var phase, env float64
	for i := 0; i < n; i++ {
		phase += freq / sr
		freq *= mul
		if i < atk {
			env = 0.18 * float64(i) / float64(atk)
		} else if i == atk {
			env = 0.18
		} else {
			env *= dec
		}
		sig := triWave(phase) * env
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig * 0.25
		wetR[i] = sig * 0.25
	}
	return masterAndFinalize(rev, sc, n, 0.18)
}

func synthSpaceRelease(rev *obsidianReverb, sc *synthScratch) []float32 {
	n := int(math.Round(float64(synthSampleRate) * 0.088))
	dryL, dryR, wetL, wetR := sc.slice(n)
	sr := float64(synthSampleRate)

	freq := 698.46
	atk := int(0.005 * sr)
	dec := math.Pow(0.0005, 1.0/float64(n-atk))
	var phase, env float64
	for i := 0; i < n; i++ {
		phase += freq / sr
		if i < atk {
			env = 0.16 * float64(i) / float64(atk)
		} else if i == atk {
			env = 0.16
		} else {
			env *= dec
		}
		sig := fastSin(phase) * env
		dryL[i] = sig
		dryR[i] = sig
		wetL[i] = sig * 0.45
		wetR[i] = sig * 0.45
	}
	return masterAndFinalize(rev, sc, n, 0.18)
}
