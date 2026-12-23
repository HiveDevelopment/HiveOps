package gamescript

// Area says which part of a 1024 pixel wide compass picture shows which part of
// a map. The picture's height is world x and its width is world y.
type Area struct {
	// World edges.
	West   int `json:"west"`  // largest y
	East   int `json:"east"`  // smallest y
	North  int `json:"north"` // largest x
	South  int `json:"south"` // smallest x
	Left   int `json:"left"`
	Right  int `json:"right"`
	Top    int `json:"top"`
	Bottom int `json:"bottom"`
	// The picture is turned by this many degrees around a world point.
	Rotation int `json:"rotation"`
	CenterX  int `json:"center_x"`
	CenterY  int `json:"center_y"`
	// Scale draws everything closer to that point. 0 means 1.
	Scale float64 `json:"scale"`
}

// areas are the values of the inspected IW4MAdmin live radar plugin (MIT licence,
// Copyright (c) RaidMax). Other maps are drawn on a plain grid.
var areas = map[string]*Area{
	"mp_afghan":      {West: 4600, East: -1100, North: 4600, South: -1400, Left: 52, Right: 898, Top: 44, Bottom: 930},
	"mp_rust":        {West: 1809, East: -225, North: 1773, South: -469, Left: 314, Right: 856, Top: 212, Bottom: 812},
	"mp_terminal":    {West: 7521, East: 2447, North: 2929, South: -513, Left: 18, Right: 1011, Top: 174, Bottom: 846},
	"mp_subbase":     {West: 1841, East: -3817, North: 2593, South: -1585, Left: 18, Right: 968, Top: 160, Bottom: 864},
	"mp_estate":      {West: 4437, East: -1240, North: 2103, South: -5077, Left: 173, Right: 942, Top: 52, Bottom: 999, Rotation: 143, CenterX: -1440, CenterY: 1920, Scale: 0.85},
	"mp_quarry":      {West: 3217, East: -2095, North: -1423, South: -5905, Left: 126, Right: 968, Top: 114, Bottom: 824},
	"mp_boneyard":    {West: 1664, East: -715, North: 2345, South: -1756, Left: 248, Right: 728, Top: 68, Bottom: 897},
	"mp_brecourt":    {West: 2575, East: -3876, North: 4240, South: -3797, Left: 240, Right: 846, Top: 180, Bottom: 934},
	"mp_checkpoint":  {West: 2329, East: -3457, North: 2153, South: -2273, Left: 30, Right: 1010, Top: 136, Bottom: 890},
	"mp_derail":      {West: 4490, East: -3807, North: 3886, South: -2775, Left: 130, Right: 892, Top: 210, Bottom: 829},
	"mp_favela":      {West: 2998, East: -1239, North: 1769, South: -2017, Left: 120, Right: 912, Top: 174, Bottom: 878},
	"mp_invasion":    {West: 980, East: -3835, North: 2540, South: -3673, Left: 20, Right: 808, Top: 0, Bottom: 1006},
	"mp_nightshift":  {West: 945, East: -2265, North: 1977, South: -2497, Left: 246, Right: 826, Top: 104, Bottom: 916},
	"mp_rundown":     {West: 3361, East: -3558, North: 3194, South: -2304, Left: 32, Right: 1030, Top: 96, Bottom: 892},
	"mp_underpass":   {West: 3615, East: -1569, North: 3761, South: -601, Left: 42, Right: 978, Top: 157, Bottom: 944},
	"mp_abandon":     {West: 2723, East: -2907, North: 3855, South: -1290, Left: 6, Right: 1016, Top: 32, Bottom: 945},
	"mp_compact":     {West: 3344, East: -1552, North: 4264, South: 0, Left: 35, Right: 1003, Top: 94, Bottom: 935},
	"mp_complex":     {West: -1218, East: -4204, North: 2867, South: -2869, Left: 282, Right: 749, Top: 48, Bottom: 991},
	"mp_crash":       {West: 2277, East: -2129, North: 1811, South: -953, Left: 52, Right: 1017, Top: 201, Bottom: 807},
	"mp_fuel2":       {West: 3193, East: -3115, North: 4324, South: -2218, Left: 39, Right: 888, Top: 24, Bottom: 906},
	"mp_overgrown":   {West: 808, East: -5393, North: 3236, South: -2052, Left: 17, Right: 1024, Top: 0, Bottom: 847},
	"mp_storm":       {West: 2097, East: -2223, North: 2537, South: -2317, Left: 79, Right: 932, Top: 20, Bottom: 995},
	"mp_strike":      {West: 2822, East: -3105, North: 3359, South: -2504, Left: 40, Right: 969, Top: 36, Bottom: 955},
	"mp_trailerpark": {West: 1666, East: -1719, North: 2027, South: -2709, Left: 152, Right: 785, Top: 50, Bottom: 931},
	"mp_vacant":      {West: 1789, East: -1393, North: 1652, South: -2089, Left: 122, Right: 909, Top: 16, Bottom: 951},
	"mp_nuked":       {West: 1211, East: -557, North: 2092, South: -2110, Left: 340, Right: 698, Top: 92, Bottom: 930},
	"mp_killhouse":   {West: 4276, East: 2973, North: 1392, South: -1164, Left: 319, Right: 758, Top: 87, Bottom: 937},
}
