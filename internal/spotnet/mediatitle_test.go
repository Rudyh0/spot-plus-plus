package spotnet

import "testing"

func TestMediaTitle(t *testing.T) {
	for in, want := range map[string]string{
		"The.Man.with.the.Bag.2026.2160p.AMZN.WEB-DL.DDP5.1.Atmos.H.265-GP-M-NLsubs-Retail-Multi": "The Man with the Bag",
		"A Talent For Murder (2026)": "A Talent For Murder",
		"Amelie (2001) x265 multisub 1080p (Le fabuleux destin d'Amélie Poulain)": "Amelie",
		"A Quiet Place - 2024": "A Quiet Place",
		"East of Eden (2026) S01- 7 afleveringen - 2160p HDR - DoVi - Atmos - H265 - NLsub": "East of Eden",
		"Steps 2026": "Steps",
		"In.a.Holidaze.2026.DL.EAC3.2160p.DV.HDR.NF.WEB.H265-WAREZCX":                          "In a Holidaze",
		"Knowing.2009.1080p.AMZN.WEB-DL.AAC2.0.AV1.DUAL-Lup1n":                                 "Knowing",
		"The Man with the Bag (2026)":                                                          "The Man with the Bag",
		"Rammstein.Live.in.Mexico.City.2026.BluRay.1080p.TrueHD.Atmos.7.1.AVC.REMUX-FraMeSToR": "Rammstein Live in Mexico City",
		"The.Goonies.1985.1080p.HMAX.WEB-DL.MULTi.DDP5.1.H.264-FUZEER":                         "The Goonies",
		"Spangas S05E03 NL":    "Spangas",
		"Spangas.S05E03.DUTCH": "Spangas",
		"1917 (2019) 2160p":    "1917",
		"2012.2009.1080p":      "2012",
		"Rebecca.2020.1080p.NF.WEB-DL.EAC3.5.1.HDR10+.AV1.DUAL-Lup1n": "Rebecca",
		"De Luizenmoeder seizoen 2":                                   "De Luizenmoeder",
		"Blade Runner 2049 (2017)":                                    "Blade Runner 2049",
		"":                                                            "",
		"2160p":                                                       "2160p",
	} {
		if got, _ := MediaTitle(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]int{"Blade Runner 2049 (2017)": 2017, "1917 (2019) 2160p": 2019, "Steps 2026": 2026, "Spangas S05E03": 0, "The.Goonies.1985.1080p": 1985} {
		if _, got := MediaTitle(in); got != want {
			t.Errorf("%q: year %d, want %d", in, got, want)
		}
	}
}
