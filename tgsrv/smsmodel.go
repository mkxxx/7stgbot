package tgsrv

type DeviceID struct {
	ID        string `gorm:"primaryKey;size:16"`
	Phone     string
	CreatedAt int64
}

type RequestedGuestPhone struct {
	GuestPhone  string `gorm:"primaryKey;size:11"`
	Phone       string
	CreatedAt   int64
	FirstOpened int64
	Cnt         int
}
