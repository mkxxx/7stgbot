package tgsrv

import (
	"7stgbot/config"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBTMacsFromTOML(t *testing.T) {
	tomlData := `
[BTMacSystem]
"CA:7E:07:37:41:48" = "pal-es spider i-wr"
"CA:7E:07:37:41:4E" = "pal-es spider i-wr"
"CA:7E:07:37:41:4F" = "pal-es spider i-wr"
"5B:00:DF:94:DD:1C" = "79990010203"

[BTMacIgnore]
"E4:AE:E4:50:2A:D5" = "TUYA_ градусник"

[BTMacAutoOpenGate]
"5B:0B:2D:AC:B1:E7" = "79990010203"

[BTMacNames]
"0C:B7:89:14:26:AB" = "серебрисый"
"10:E9:53:FB:E9:AE" = "невидимка"
`

	type Config struct {
		BTMacSystem       map[string]string
		BTMacIgnore       map[string]string
		BTMacAutoOpenGate map[string]string
		BTMacNames        map[string]string
	}
	var result Config
	_, err := toml.Decode(tomlData, &result)
	if err != nil {
		t.Fatalf("Ошибка парсинга TOML: %v", err)
	}
	{
		got := result.BTMacIgnore["E4:AE:E4:50:2A:D5"]
		want := "TUYA_ градусник"
		if want != got {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	{
		got := result.BTMacAutoOpenGate["5B:0B:2D:AC:B1:E7"]
		want := "79990010203"
		if want != got {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestPalEsTimeGroupsFromJson(t *testing.T) {
	jsonData := `{
    "err": null,
    "errId": 0,
    "msg": "success",
    "groups": {
        "count": 1,
        "start": 0,
        "len": 1,
        "list": [
            {
                "_id": "19292",
                "createdAt": "2026-03-31T05:52:41.993Z",
                "orgId": "15479",
                "deviceId": "4G600215575",
                "groupName": "shop",
                "timeArray": [
                    {
                        "s": 540,
                        "e": 1200,
                        "d": 1
                    },
                    {
                        "s": 0,
                        "e": 1375,
                        "d": 2
                    }
                ],
                "startTime": 0,
                "endTime": 1440,
                "days": "1234567",
                "startDate": 1777582800,
                "endDate": 1792097998,
                "groupUuid": "19292",
                "crc32": 1330448267
            }
        ]
    }
}
`
	var tg PalEsTimeGroups
	err := json.Unmarshal([]byte(jsonData), &tg)
	if err != nil {
		t.Fatalf("Ошибка парсинга: %v", err)
	}
	tg.init()
	if tg.Groups.List[0].Days != "1234567" {
		t.Errorf("got = %v, want %v", tg.Groups.List[0].Days, "1234567")
	}
	if tg.Groups.List[0].GroupName != "shop" {
		t.Errorf("got = %v, want %v", tg.Groups.List[0].GroupName, "shop")
	}
	if tg.Groups.List[0].StartDate != 1777582800 {
		t.Errorf("got = %v, want %v", tg.Groups.List[0].StartDate, 1777582800)
	}
	if len(tg.Groups.List[0].TimeArray) != 2 {
		t.Errorf("got = %v, want %v", len(tg.Groups.List[0].TimeArray), 2)
	}
	loc, _ := time.LoadLocation("Europe/Moscow")
	type test struct {
		groupId   string
		groupName string
		date      time.Time
		want      bool
	}
	tests := []test{
		{"", "shop", time.Date(2026, time.March, 31, 0, 0, 0, 0, loc), false},
		{"", "shop", time.Date(2026, time.June, 1, 0, 0, 0, 0, loc), true},
		{"", "shop", time.Date(2026, time.June, 1, 12, 0, 0, 0, loc), true},
		{"", "shop", time.Date(2026, time.June, 7, 0, 0, 0, 0, loc), false},
		{"", "shop", time.Date(2026, time.June, 7, 9, 0, 0, 0, loc), true},
		{"", "shop", time.Date(2026, time.June, 7, 8, 59, 0, 0, loc), false},
		{"", "shop", time.Date(2026, time.June, 7, 20, 0, 0, 0, loc), true},
		{"", "shop", time.Date(2026, time.June, 7, 20, 1, 0, 0, loc), false},
		{"", "shop", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), false},

		{"19292", "", time.Date(2026, time.March, 31, 0, 0, 0, 0, loc), false},
		{"19292", "", time.Date(2026, time.June, 1, 0, 0, 0, 0, loc), true},
		{"19292", "", time.Date(2026, time.June, 1, 12, 0, 0, 0, loc), true},
		{"19292", "", time.Date(2026, time.June, 7, 0, 0, 0, 0, loc), false},
		{"19292", "", time.Date(2026, time.June, 7, 9, 0, 0, 0, loc), true},
		{"19292", "", time.Date(2026, time.June, 7, 8, 59, 0, 0, loc), false},
		{"19292", "", time.Date(2026, time.June, 7, 20, 0, 0, 0, loc), true},
		{"19292", "", time.Date(2026, time.June, 7, 20, 1, 0, 0, loc), false},
		{"19292", "", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), false},

		{"", "xxx", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), true},
		{"", "", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), true},
	}
	for _, tt := range tests {
		got := tg.contains(tt.groupId, tt.groupName, tt.date)
		if tt.want != got {
			t.Errorf("%s  got %v, want %v", tt.date.Format("2006-01-02 15:04:05"), got, tt.want)
		}
	}
	got := tg.Groups.List[0].Id
	want := "19292"
	if want != got {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPalEsEmptyTimeGroups(t *testing.T) {
	var tg PalEsTimeGroups
	tg.init()
	loc, _ := time.LoadLocation("Europe/Moscow")
	type test struct {
		groupId   string
		groupName string
		date      time.Time
		want      bool
	}
	tests := []test{
		{"", "shop", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), true},
		{"", "xxx", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), true},
		{"", "", time.Date(2026, time.November, 1, 12, 0, 0, 0, loc), true},
	}
	for _, tt := range tests {
		got := tg.contains(tt.groupId, tt.groupName, tt.date)
		if tt.want != got {
			t.Errorf("%s  got %v, want %v", tt.date.Format("2006-01-02 15:04:05"), got, tt.want)
		}
	}
}

func TestPalesUser(t *testing.T) {
	u := PalESUser{Firstname: "Михаил", Lastname: "105"}
	if !u.hasPlotNumber("105") {
		t.Errorf("got \"%s %s\" not has 105", u.Firstname, u.Lastname)
	}
}

func TestHitCounter(t *testing.T) {
	c := &HitCounter{N: 5}
	c.init()
	{
		got := c.count(time.Minute)
		want := 0
		if got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	loc, _ := time.LoadLocation("Europe/Moscow")
	type test struct {
		time time.Time
		want int
	}
	tests := []test{
		{time.Date(2026, time.April, 6, 20, 30, 0, 0, loc), 1},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 1},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 2},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 3},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 4},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 5},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), 5},
		{time.Date(2026, time.April, 6, 20, 33, 0, 0, loc), 5},
		{time.Date(2026, time.April, 6, 20, 34, 0, 0, loc), 2},
		{time.Date(2026, time.April, 6, 20, 36, 0, 0, loc), 1},
	}
	for i, tt := range tests {
		c.hit(tt.time)
		got := c.count(time.Minute)
		if tt.want != got {
			t.Errorf("%d: got %v, want %v", i, got, tt.want)
		}
	}
	for i := 0; i < 100; i++ {
		c.hit(time.Date(2026, time.April, 6, 20, 36, 0, 0, loc))
	}
	tests = []test{
		{time.Date(2026, time.April, 6, 20, 36, 0, 0, loc), 5},
		{time.Date(2026, time.April, 6, 20, 38, 0, 0, loc), 1},
	}
}

func TestRateWatcher(t *testing.T) {
	w := &RateWatcher{Duration: time.Minute, ThrottleDuration: 3 * time.Minute}
	w.Init(5)
	loc, _ := time.LoadLocation("Europe/Moscow")
	type test struct {
		time time.Time
		want bool
	}
	tests := []test{
		{time.Date(2026, time.April, 6, 20, 30, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), false},
		{time.Date(2026, time.April, 6, 20, 32, 0, 0, loc), false},
		{time.Date(2026, time.April, 6, 20, 33, 0, 0, loc), false},
		{time.Date(2026, time.April, 6, 20, 34, 0, 0, loc), false},
		{time.Date(2026, time.April, 6, 20, 34, 59, 0, loc), false},
		{time.Date(2026, time.April, 6, 20, 35, 0, 0, loc), true},
		{time.Date(2026, time.April, 6, 20, 36, 0, 0, loc), true},
	}
	for i, tt := range tests {
		got := w.hit(tt.time)
		if tt.want != got {
			t.Errorf("%d: got %v, want %v", i, got, tt.want)
		}
	}
}

type TestConfig struct {
	OpenSchedule map[string]int // "09:00"=10\n"10:30"=5\n"22:00"=15   "hh:mm"=number_of_minutes
}

func TestOpenSchedule(t *testing.T) {
	tomlData := `
[OpenSchedule]
"08:30" = 10
"10:00" = 5
"21:00" = 10
"23:00" = 15
`
	var cfg TestConfig
	_, err := toml.Decode(tomlData, &cfg)
	if err != nil {
		t.Fatalf("Ошибка парсинга TOML: %v", err)
	}
	loc, _ := time.LoadLocation("Europe/Moscow")
	type test struct {
		date time.Time
		want int
	}
	tests := []test{
		{time.Date(2026, time.April, 27, 0, 0, 0, 0, loc), 15},
		{time.Date(2026, time.April, 27, 8, 29, 0, 0, loc), 15},
		{time.Date(2026, time.April, 27, 8, 30, 0, 0, loc), 10},
		{time.Date(2026, time.April, 27, 9, 59, 0, 0, loc), 10},
		{time.Date(2026, time.April, 27, 10, 0, 0, 0, loc), 5},
		{time.Date(2026, time.April, 27, 21, 0, 0, 0, loc), 10},
		{time.Date(2026, time.April, 27, 23, 0, 0, 0, loc), 15},
		{time.Date(2026, time.April, 27, 23, 59, 0, 0, loc), 15},
	}
	{
		sch := NewOpenSchedule(cfg.OpenSchedule)
		for _, tt := range tests {
			got := sch.period(tt.date)
			if got != tt.want {
				t.Errorf("%s  got %v, want %v", tt.date.Format("15:04"), got, tt.want)
			}
		}
	}
	{
		sch := NewOpenSchedule(nil)
		for _, tt := range tests {
			got := sch.period(tt.date)
			if got != 55500000 {
				t.Errorf("%s  got %v, want %v", tt.date.Format("15:04"), got, tt.want)
			}
		}
	}
}

func TestFindPhoneWithMissingDigit(t *testing.T) {
	type test struct {
		ph   string
		want string
	}
	{
		phones := map[string]*PalESUser{
			"79991234567": nil,
		}
		tests := []test{
			{"7991234567", "79991234567"},
			{"7999234567", "79991234567"},
			{"7999134567", "79991234567"},
			{"7999124567", "79991234567"},
			{"7999123567", "79991234567"},
			{"7999123467", "79991234567"},
			{"7999123457", "79991234567"},
			{"7999123456", "79991234567"},
		}
		for _, tt := range tests {
			got := findPhoneWithMissingDigit(phones, tt.ph)
			if got != tt.want {
				t.Errorf("%q: got %q, want %q", tt.ph, got, tt.want)
			}
		}
	}
	{
		phones := map[string]*PalESUser{
			"79991234567": nil,
			"79990234567": nil,
		}
		tests := []test{
			{"7999234567", ""},
		}
		for _, tt := range tests {
			got := findPhoneWithMissingDigit(phones, tt.ph)
			if got != tt.want {
				t.Errorf("%q: got %q, want %q", tt.ph, got, tt.want)
			}
		}
	}
}

func TestEqualsLossy(t *testing.T) {
	type test struct {
		failingChars string
		lossy        string
		target       string
		want         bool
	}
	tests := []test{
		{"4", "7999123567", "79991234567", true},
		{"", "7999123567", "79991234567", false},
		{"47", "7999123567", "79991234567", true},
		{"47", "799912356", "79991234567", true},
		{"47", "99912356", "79991234567", true},
		{"47", "9912356", "79991234567", false},
	}
	for _, tt := range tests {
		got := equalsLossy(tt.failingChars, tt.lossy, tt.target)
		if got != tt.want {
			t.Errorf("%q %q %q: got %v, want %v", tt.failingChars, tt.lossy, tt.target, got, tt.want)
		}
	}

}

func TestGenerateCode(t *testing.T) {
	type test struct {
		badKeys string
		rand    int
		want    string
		codes   map[string]bool
	}
	codes := make(map[string]bool)
	tests := []test{ // единица добавляется в старший разряд
		{"", 23456, "123456", codes},
		{"", 23456, "123457", codes},
		{"", 23456, "123458", codes},
		{"4", 0, "100000", nil},
		{"45", 0, "100000", nil},
		{"456", 0, "100000", nil},
		{"4", -1, "999999", nil},
		{"45", -1, "999999", nil},
		{"456", -1, "999999", nil},
		{"4", -2, "999998", nil},
		{"45", -2, "999998", nil},
		{"456", -2, "999998", nil},
		{"4", -4, "999996", nil},
		{"45", -4, "999996", nil},
		{"456", -4, "999993", nil},
		{"4", -5, "999995", nil},
		{"45", -5, "999993", nil},
		{"456", -5, "999992", nil},
		{"4", -6, "999993", nil},
		{"45", -6, "999992", nil},
		{"456", -6, "999991", nil},
	}
	for _, tt := range tests {
		i := 0
		f := func(n int) int {
			i++
			if tt.rand < 0 {
				return n + tt.rand + i - 1
			}
			return tt.rand + i - 1
		}
		got := generateCodeFunc(f, len(tt.want), tt.badKeys, codes)
		if tt.codes != nil {
			tt.codes[got] = true
		}
		if got != tt.want {
			t.Errorf("%q: got %v, want %v", tt.badKeys, got, tt.want)
		}
	}
}

func TestParseSMS(t *testing.T) {
	type test struct {
		args      string
		phone     string
		sms       string
		relevance time.Duration
	}
	tests := []test{
		{"+79990010705 hi", "+79990010705", "hi", 0},
		{"1h  +79990010705 hi", "+79990010705", "hi", time.Hour},
		{"+7  ( 999 )  001- 07-0 5   hi", "+79990010705", "hi", 0},
		{"8  ( 9 9 9 )  001- 07-0 5   привет как дела?", "89990010705", "привет как дела?", 0},
		{"8   9 9 9   001- 07-0 5   привет как дела?", "89990010705", "привет как дела?", 0},
		{"8   9 9 9   -0-0-1- 07-0 5   привет как дела?", "89990010705", "привет как дела?", 0},
		{"8 -- ( 999 )  001- 07-0 5   привет", "", "", 0},
	}
	for i, tt := range tests {
		phone, sms, relevance := parseMattermostSMSCmd(tt.args)
		if phone != tt.phone || sms != tt.sms || relevance != tt.relevance {
			t.Errorf("%d: got %s %s %v, want %s %s %v", i, phone, sms, relevance, tt.phone, tt.sms, tt.relevance)
		}
	}
}

func TestCheckAndOpen2(t *testing.T) {
	type test struct {
		RSSI int
		want bool
		time int64
	}
	var cfg config.Config
	cfg.BLEResumeAbsenceDurationSec = 120
	cfg.GateOpeningSec = 20
	cfg.GateDwellTimeSec = 15

	tests := []test{
		// 0-4
		{-99, true, 1785660000},
		{-99, false, 1785660000 + 30},
		{-99, false, 1785660000 + 30 + 30},
		{-99, true, 1785660000 + 30 + 30 + 121},
		{-99, false, 1785660000 + 30 + 30 + 121 + 30},
		// 5-10
		{-99, true, 1785661000},
		{-98, false, 1785661000 + 30},
		{-92, true, 1785661000 + 30 + 11},
		{-99, false, 1785661000 + 30 + 11 + 30},
		{-92, false, 1785661000 + 30 + 11 + 30 + 45},
		{-91, true, 1785661000 + 30 + 11 + 30 + 45 + 1},
		// 11-15
		{-99, true, 1785662000},
		{-98, false, 1785662000 + 30},
		{-99, false, 1785662000 + 30 + 11},
		{-92, true, 1785662000 + 30 + 11 + 1},
		{-99, false, 1785662000 + 30 + 11 + 1 + 30},
	}
	var gk BLEGatekeeper
	gk.init()

	for i, tt := range tests {
		bt := BLETracking{MAC: "B8:59:C8:26:28:38", Time: tt.time, RSSI: tt.RSSI}
		got := false
		gk.checkAndOpenFunc([]*BLETracking{&bt}, &cfg, bt.AsTime().Add(2*time.Second),
			func(bt *BLETracking, cfg *config.Config, priority bool) bool {
				got = true
				return true
			})
		if got != tt.want {
			t.Errorf("got %v, want %v for test[%d]", got, tt.want, i)
		}
	}
}

func BenchmarkGORM(b *testing.B) {
	const db2Name = "../gate2.db"
	db, err := gorm.Open(sqlite.Open(db2Name), &gorm.Config{})
	if err != nil {
		b.Errorf("open %s error: %v", db2Name, err)
		return
	}
	for b.Loop() {
		{
			ctx := context.Background()
			_, err := gorm.G[DeviceID](db).Where("id = ?", "1234567890123456").Find(ctx)
			if err != nil {
				b.Errorf("%v", err)
			}
		}
		{
			ctx := context.Background()
			_, err := gorm.G[DeviceID](db).Where("id = ?", "12345678901234561").Find(ctx)
			if err != nil {
				b.Errorf("%v", err)
			}
		}
	}
}
