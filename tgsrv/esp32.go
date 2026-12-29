package tgsrv

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Известные типы BLE Adv Data (Спецификация Bluetooth SIG)
const (
	DataTypeFlags          = 0x01 // Флаги устройства
	DataTypeServiceUUID16  = 0x03 // Полный список 16-бит UUID сервисов
	DataTypeLocalNameShort = 0x08 // Сокращенное имя устройства
	DataTypeLocalNameFull  = 0x09 // Полное имя устройства
	DataTypeTxPower        = 0x0A // Мощность передатчика
	DataTypeServiceData16  = 0x16 // Данные сервиса (16-бит UUID), например Xiaomi
	DataTypeManufacturer   = 0xFF // Данные производителя (Manufacturer Specific Data)
)

// {"mac":"5B:00:DF:94:DD:1C","rssi":-71,"location":2,"time":1775136766,    "uuid":"","name":"iTAG  ","company_id":56604,"raw":"..."}
type BLETracking struct {
	MAC           string
	RSSI          int
	Name          string
	UUID          string
	CompanyId     int `json:"company_id"`
	Location      int
	Time          int64 // seconds
	Count         int
	Raw           string
	DeviceID      string `json:"device_id"`
	DeviceTimeMin string `json:"device_time_min"` // unix seconds / 60 - 29964000
	DeviceSign    string `json:"device_sign"`
	RawData       *BLEData
}

func (t *BLETracking) timestamp() string {
	return t.AsTime().In(Location).Format("2006-01-02 15:04:05")
}

func (t *BLETracking) AsTime() time.Time {
	return time.Unix(t.Time, 0)
}

func (t *BLETracking) String() string {
	return t.StringNow(time.Time{})
}

func (t *BLETracking) StringNow(now time.Time) string {
	var sb strings.Builder
	sb.WriteString("BT-MAC ")
	sb.WriteString(t.MAC)
	if t.Name != "" {
		sb.WriteString(" \"")
		sb.WriteString(t.Name)
		sb.WriteString("\"")
	}
	if t.UUID != "" {
		sb.WriteString(" ")
		sb.WriteString(t.UUID)
	}
	if t.CompanyId != 0 {
		sb.WriteString(" Company: ")
		sb.WriteString(strconv.Itoa(t.CompanyId))
	}
	sb.WriteString(" RSSI: ")
	sb.WriteString(strconv.Itoa(t.RSSI))
	sb.WriteString(" Location: ")
	sb.WriteString(strconv.Itoa(t.Location))
	sb.WriteString(" N: ")
	sb.WriteString(strconv.Itoa(t.Count))
	if t.Time != 0 {
		sb.WriteString(" Time: ")
		sb.WriteString(t.timestamp())
		if !now.IsZero() {
			sb.WriteString(" (")
			sb.WriteString(now.Sub(t.AsTime()).Round(time.Millisecond).String())
			sb.WriteString(" ago)")
		}
	}
	if t.DeviceID != "" {
		sb.WriteString(" Device: ")
		sb.WriteString(t.DeviceID)
		sb.WriteString(" ")
		sb.WriteString(t.DeviceTimeMin)
		sb.WriteString(" ")
		sb.WriteString(t.DeviceSign)
	}

	t.initRawData()
	if t.RawData != nil {
		sb.WriteString(" Raw[")
		sb.WriteString(t.RawData.String())
		sb.WriteString("]")
	}
	return sb.String()
}

func (t *BLETracking) initRawData() {
	if t.Raw == "" || t.RawData != nil {
		return
	}
	bd, err := ParseRawBLE(t.Raw)
	t.RawData = bd
	if err != nil {
		Logger.Errorf("error parsing %q: %v", t.Raw, err)
	}
}

func (t *BLETracking) DeviceIDAndMinute(secret string) (deviceID string, minute time.Time, valid bool) {
	t.initRawData()
	if len(t.DeviceID) != 16 {
		return "", minute, false
	}
	const epochOffsetMinutes int64 = 29964000
	deviceTimeMin, err := strconv.ParseInt(t.DeviceTimeMin, 16, 64)
	if err != nil {
		return t.DeviceID, minute, false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t.DeviceID + ":" + t.DeviceTimeMin))
	expectedSign := hex.EncodeToString(mac.Sum(nil)[:8])
	valid = strings.EqualFold(t.DeviceSign, expectedSign)

	minute = time.Unix((deviceTimeMin+epochOffsetMinutes)*60, 0)

	return t.DeviceID, minute, valid
}

type BLEFlags struct {
	LELimitedDiscoverable bool // Ограниченный режим обнаружения (быстро выключается)
	LEGeneralDiscoverable bool // Обычный режим обнаружения (виден всегда)
	BREDRNotSupported     bool // Чистый BLE-девайс (классический Bluetooth НЕ поддерживается)
	SimultaneousLE_BR     bool // Поддерживает одновременно BLE и классический BT (на стороне контроллера)
	SimultaneousLE_Host   bool // Поддерживает одновременно BLE и классический BT (на стороне хоста)
	All                   byte
}

func (f *BLEFlags) String() string {
	if f == nil {
		return ""
	}
	return hex.EncodeToString([]byte{f.All})
}

type ManufacturerItem struct {
	ID   uint16
	Data []byte
}

type IBeacon struct {
	UUID    string
	Major   uint16
	Minor   uint16
	TxPower int8
}

func (b *IBeacon) String() string {
	return fmt.Sprintf("iBeacon UUID: %s Major: %d Minor: %d Power at 1m: %d", b.UUID, b.Major, b.Minor, b.TxPower)
}

type BLEData struct {
	LocalName     string
	TxPower       int8
	ServiceUUIDs  []string
	ServiceData   map[string][]byte
	Manufacturers []ManufacturerItem // Главный (не-Google) блок всегда под индексом [0]
	IBeacon       *IBeacon           // Ваша существующая структура iBeacon
	Flags         *BLEFlags
}

func (bd *BLEData) String() string {
	sb := strings.Builder{}
	if bd.LocalName != "" {
		sb.WriteString(`"`)
		sb.WriteString(bd.LocalName)
		sb.WriteString(`"`)
	}
	if bd.TxPower != 0 {
		sb.WriteString(" pw: ")
		sb.WriteString(strconv.Itoa(int(bd.TxPower)))
	}
	if len(bd.ServiceUUIDs) != 0 {
		sb.WriteString(" UUID: ")
		sb.WriteString(strings.Join(bd.ServiceUUIDs, ","))
	}
	if bd.IBeacon != nil {
		sb.WriteString(" ")
		sb.WriteString(bd.IBeacon.String())
	} else {
		for _, m := range bd.Manufacturers {
			sb.WriteString(" Manufacturer: ")
			sb.WriteString(strconv.Itoa(int(m.ID)))
			if len(m.Data) != 0 {
				sb.WriteString(" Data: ")
				sb.WriteString(hex.EncodeToString(m.Data))
			}
		}
	}
	if bd.Flags != nil {
		sb.WriteString(" Flags: ")
		sb.WriteString(bd.Flags.String())
	}
	if len(bd.ServiceData) != 0 {
		sb.WriteString(" ServiceData: ")
		i := 0
		for k, v := range bd.ServiceData {
			if i != 0 {
				sb.WriteString(",")
			}
			sb.WriteString(k)
			sb.WriteString(":")
			sb.WriteString(hex.EncodeToString(v))
			i++
		}
	}
	return sb.String()
}

// ParseRawBLE парсит сырой массив байт (adv_data + scan_rsp)
func ParseRawBLE(p string) (*BLEData, error) {
	var data BLEData
	data.ServiceData = make(map[string][]byte)

	payload, err := hex.DecodeString(p)
	if err != nil {
		return &data, err
	}
	hasFullName := false
	offset := 0
	for offset < len(payload) {
		length := int(payload[offset])
		// Пропускаем нулевое выравнивание между adv_data и scan_rsp
		if length == 0 {
			offset++
			continue
		}
		if offset+length+1 > len(payload) {
			break
		}
		adType := payload[offset+1]
		adData := payload[offset+2 : offset+length+1]
		offset += length + 1
		switch adType {
		case DataTypeLocalNameShort:
			if !hasFullName {
				data.LocalName = string(adData)
			}

		case DataTypeLocalNameFull:
			data.LocalName = string(adData)
			hasFullName = true

		case DataTypeTxPower:
			if len(adData) >= 1 {
				data.TxPower = int8(adData[0])
			}

		case 0x02, DataTypeServiceUUID16:
			for i := 0; i+2 <= len(adData); i += 2 {
				uuid := binary.LittleEndian.Uint16(adData[i : i+2])
				data.ServiceUUIDs = append(data.ServiceUUIDs, fmt.Sprintf("0x%04X", uuid))
			}

		case 0x06, 0x07:
			for i := 0; i+16 <= len(adData); i += 16 {
				revUUID := make([]byte, 16)
				for b := 0; b < 16; b++ {
					revUUID[b] = adData[i+15-b]
				}
				data.ServiceUUIDs = append(data.ServiceUUIDs, fmt.Sprintf("%x-%x-%x-%x-%x",
					revUUID[0:4], revUUID[4:6], revUUID[6:8], revUUID[8:10], revUUID[10:16]))
			}

		case DataTypeServiceData16:
			if len(adData) >= 2 {
				uuid := fmt.Sprintf("0x%04X", binary.LittleEndian.Uint16(adData[0:2]))
				data.ServiceData[uuid] = append([]byte(nil), adData[2:]...)
			}

		case DataTypeManufacturer:
			if len(adData) >= 2 {
				mfID := binary.LittleEndian.Uint16(adData[0:2])
				mfPayload := append([]byte(nil), adData[2:]...)

				data.Manufacturers = append(data.Manufacturers, ManufacturerItem{ID: mfID, Data: mfPayload})

				// Если под индексом [0] оказался Google (0x00E0), а добавленный элемент — другой вендор, меняем их местами
				if len(data.Manufacturers) > 1 && data.Manufacturers[0].ID == 0x00E0 && mfID != 0x00E0 {
					last := len(data.Manufacturers) - 1
					data.Manufacturers[0], data.Manufacturers[last] = data.Manufacturers[last], data.Manufacturers[0]
				}
				// Разбор Apple iBeacon (0x004C + префикс 0x02 0x15)
				if mfID == 0x004C && len(mfPayload) >= 23 && mfPayload[0] == 0x02 && mfPayload[1] == 0x15 {
					b := mfPayload[2:18]
					data.IBeacon = &IBeacon{
						UUID:    fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]),
						Major:   binary.BigEndian.Uint16(mfPayload[18:20]),
						Minor:   binary.BigEndian.Uint16(mfPayload[20:22]),
						TxPower: int8(mfPayload[22]),
					}
				}
			}

		case DataTypeFlags:
			if len(adData) >= 1 {
				flagsByte := adData[0]
				data.Flags = &BLEFlags{
					LELimitedDiscoverable: (flagsByte & 0x01) != 0,
					LEGeneralDiscoverable: (flagsByte & 0x02) != 0,
					BREDRNotSupported:     (flagsByte & 0x04) != 0,
					SimultaneousLE_BR:     (flagsByte & 0x08) != 0,
					SimultaneousLE_Host:   (flagsByte & 0x10) != 0,
					All:                   flagsByte,
				}
			}
		}
	}

	return &data, nil
}
