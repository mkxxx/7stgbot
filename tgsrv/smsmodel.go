package tgsrv

import "time"

type DeviceID struct {
	ID        string `gorm:"primaryKey;size:16"`
	Phone     string
	CreatedAt int64
}

type RequestedGuestPhone struct {
	GuestPhone       string `gorm:"primaryKey;size:11"`
	Phone            string
	CreatedAt        int64
	FirstOpened      int64
	LastOpened       int64
	HoursBeforeFirst int64
	HoursAfterFirst  int64
	HoursAfterLast   int64
	ExpirationTime   int64
	CntLimit         int
	Cnt              int
}

func (p *RequestedGuestPhone) IsActive(now time.Time) bool {
	if p == nil {
		return false
	}
	if p.CntLimit != 0 && p.Cnt >= p.CntLimit {
		return false
	}
	if p.ExpirationTime != 0 && p.ExpirationTime < now.Unix() {
		return false
	}
	if p.HoursBeforeFirst != 0 && p.FirstOpened == 0 && p.CreatedAt+p.HoursBeforeFirst*3600 < now.Unix() {
		return false
	}
	if p.HoursAfterFirst != 0 && p.FirstOpened != 0 && p.FirstOpened+p.HoursAfterFirst*3600 < now.Unix() {
		return false
	}
	if p.HoursAfterLast != 0 && p.LastOpened != 0 && p.LastOpened+p.HoursAfterLast*3600 < now.Unix() {
		return false
	}
	return true
}

func (p *RequestedGuestPhone) Opened(now time.Time) {
	p.Cnt++
	p.LastOpened = now.Unix()
	if p.FirstOpened == 0 {
		p.FirstOpened = p.LastOpened
	}
}
