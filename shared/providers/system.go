package providers

// System returns the system (non-BYOK) fallback providers in priority order:
// TorBox, RealDebrid, AllDebrid. Empty keys are skipped, and a system key equal
// to the user's own BYOK key is skipped so the chain never lists it twice.
func System(tb, rd, ad, userTB, userRD string) []Provider {
	var list []Provider
	if tb != "" && tb != userTB {
		list = append(list, NewTorBox(tb))
	}
	if rd != "" && rd != userRD {
		list = append(list, NewRealDebrid(rd))
	}
	if ad != "" {
		list = append(list, NewAllDebrid(ad))
	}
	return list
}
