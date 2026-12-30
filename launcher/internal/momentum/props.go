package momentum

import "strings"

// How wide each recorded property is. A replay names its properties but not their widths, so one with a property that
// isn't here is refused. From the format notes of momtv.js (MIT, © 2026 caixax, github.com/caixax/momtv.js).

type form int

const (
	raw       form = iota // parts × bits
	coord                 // parts × the engine's coordinate of variable length
	text                  // 9 bits of length, then bytes
	elements              // one element of an array: its index first
	vector                // the same, but element 0 is the length
	twoModels             // an array whose index has just enough bits
)

type lead int

const (
	none   lead = iota
	oneBit      // "relative to this tick"
	varint      // how many ticks back
)

type prop struct {
	form   form
	parts  int
	bits   int
	length int
	lead   lead
}

var props = map[string]prop{}

func init() {
	for bits, names := range map[int]string{
		1:  "m_bBurstMode m_bCanAirJump m_bClientSideAnimation m_bRefreshAirJumpOnLand m_bShouldIgnoreOffsetAndAccuracy m_bSimulatedEveryTick",
		2:  "m_iState m_nMuzzleFlashParity m_nViewModelIndex m_iViewModelIndex m_ubEFNoInterpParity",
		3:  "m_nAnimationParity m_nNewSequenceParity m_nResetEventsParity",
		4:  "m_dropTeleportState",
		5:  "m_cellbits",
		8:  "defragTimerFlags m_eRunStyle m_flPlaybackRate m_iClip1 m_nMajorNum m_nMinorNum m_nRenderMode m_nSegmentsCount m_nSegmentCheckpointsCount m_state m_vecViewOffset[0] m_vecViewOffset[1] moveStatus",
		10: "m_nSkin m_vecViewOffset[2]",
		11: "m_angEyeAngles[0] m_angEyeAngles[1] m_fFlags",
		12: "m_cellX m_cellY m_cellZ",
		13: "m_angRotation[0] m_angRotation[1] m_angRotation[2]",
		15: "m_fEffects",
		16: "m_trackId",
		23: "m_hActiveWeapon m_hOwner m_hOwnerEntity m_hPrimaryTimer m_hWeapon moveparent",
		32: "acceleration friction maxspeed m_flGroundPositionZ m_flNextPrimaryAttack m_flNextSecondaryAttack m_flRenderBottom m_flRenderHeight m_flRenderSafeHeight m_flTimeWeaponIdle m_vecVelocity[0] m_vecVelocity[1] m_vecVelocity[2] wishVel[2] " +
			"m_afButtonDisabled m_afButtonForced m_clrModelPrimary m_clrModelSecondary m_clrRender m_iEarlyJumpTiming m_nBody m_nButtonsToggled m_nPhysicalButtons m_nModelIndex",
	} {
		for _, n := range strings.Fields(names) {
			props[n] = prop{parts: 1, bits: bits}
		}
	}
	for _, n := range strings.Fields("damageBoostEndTick defragTimerEndTick flightEndTick hasteEndTick slickEndTick m_iJumpTick m_iLandTick m_nNextThinkTick m_flSmackTime") {
		props[n] = prop{parts: 1, bits: 32, lead: oneBit}
	}
	for n, p := range map[string]prop{
		"m_angRotation":            {parts: 3, bits: 13},
		"m_vecMinsPreScaled":       {parts: 3, bits: 32},
		"m_vecMaxsPreScaled":       {parts: 3, bits: 32},
		"m_vecOrigin":              {parts: 3, bits: 10}, // within a cell: 5 whole bits, 5 of fraction
		"wishVel":                  {parts: 2, bits: 32},
		"m_dNetworkRunTime":        {parts: 2, bits: 32, lead: varint},
		"m_nSequence":              {parts: 1, bits: 8, lead: varint},
		"m_limitedRunSplitsB64":    {form: text},
		"m_iReserveAmmo":           {form: elements, parts: 1, bits: 32},
		"m_hMyWeapons":             {form: elements, parts: 1, bits: 23},
		"m_hViewModel":             {form: twoModels, parts: 1, bits: 23},
		"m_trackIds":               {form: vector, parts: 1, bits: 16, length: 3},
		"m_renderMode":             {form: vector, parts: 1, bits: 32, length: 3},
		"m_bCanSwitchPrimaryTimer": {form: vector, parts: 1, bits: 1, length: 3},
		"m_renderPoints":           {form: vector, parts: 2, bits: 32, length: 7},

		"CMomentumPlayer m_vecOrigin":    {parts: 2, bits: 32},
		"CMomentumPlayer m_vecOrigin[2]": {parts: 1, bits: 32},
		"CFuncRotating m_vecOrigin":      {form: coord, parts: 3},
		"CBaseDoor m_vecOrigin":          {form: coord, parts: 3},
	} {
		props[n] = p
	}
}

// classes are the things a surf run may record. The widths above hold for these.
var classes = map[string]bool{
	playerClass: true, "CMomentumViewModel": true, "CMomentumPistol": true, "CMomentumKnife": true, "CMomentumTimerInstance": true,
	"CMomentumZoneRegion": true, "CFuncBrush": true, "CFuncRotating": true, "CBaseButton": true, "CBaseDoor": true,
}

func propOf(class, name string) (prop, bool) {
	if p, ok := props[class+" "+name]; ok {
		return p, true
	}
	p, ok := props[name]
	return p, ok
}

func (p prop) index(r *bits) int {
	switch p.form {
	case elements, vector:
		return r.short()
	case twoModels:
		return int(r.read(2))
	}
	return 0
}

func (p prop) value(r *bits, element int) (v [3]uint32) {
	switch p.lead {
	case oneBit:
		r.read(1)
	case varint:
		r.varint()
	}
	switch {
	case p.form == text:
		r.skip(int(r.read(9)) * 8)
	case p.form == coord:
		for range p.parts {
			whole, fraction := r.flag(), r.flag()
			if whole || fraction {
				r.read(1)
			}
			if whole {
				r.read(16)
			}
			if fraction {
				r.read(5)
			}
		}
	case p.form == vector && element == 0:
		r.read(p.length)
	default:
		for i := range p.parts {
			v[i] = r.read(p.bits)
		}
	}
	return v
}
