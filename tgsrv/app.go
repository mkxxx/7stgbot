package tgsrv

import (
	"7stgbot/gate"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc64"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	sessionCookieName = "gate_session"

	msgKindCliCnt = "cli_cnt"
	msgKindMsgPer = "msg_per"
	msgKindSys    = "sys_event"
	msgKindCam    = "cam"
)

var (
	webAuthnConfig *webauthn.WebAuthn
	mu             sync.Mutex
	notDigitRE     = regexp.MustCompile(`[^0-9]`)
	ipv4Regex      = regexp.MustCompile(`^(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)$`)
)

type webauthnEntry struct {
	data      *webauthn.SessionData
	createdAt time.Time
}

var webauthnCtxDB = make(map[string]webauthnEntry)

type Pair[K, V any] struct {
	Key   K
	Value V
}

type ChatAuthorization struct {
	token        string
	phone        string
	localIP      string
	realIP       string
	mac          string
	phoneByMAC   string
	nameByMAC    string
	hasOpenRight bool
	deadline     time.Time
}

func (a *ChatAuthorization) hasTextRight() bool {
	return a.hasOpenRight || strings.HasPrefix(a.realIP, "10.66.66.") || a.nameByMAC != ""
}

func (a *ChatAuthorization) validForMessage(now time.Time) bool {
	return a.hasTextRight() || now.Before(a.deadline)
}

type WebUser struct {
	Phone       string
	Credentials []webauthn.Credential
}

func (u *WebUser) Type() string { return "WebUser" }
func (u *WebUser) ID() string   { return u.Phone }
func (u *WebUser) MarshalData() (string, error) {
	data, err := json.Marshal(u.Credentials)
	return string(data), err
}
func (u *WebUser) UnmarshalData(data string) error {
	return json.Unmarshal([]byte(data), &u.Credentials)
}

type HTTPSession struct {
	Token string
	Phone string
}

func (s *HTTPSession) Type() string                    { return "HTTPSession" }
func (s *HTTPSession) ID() string                      { return s.Token }
func (s *HTTPSession) MarshalData() (string, error)    { return s.Phone, nil }
func (s *HTTPSession) UnmarshalData(data string) error { s.Phone = data; return nil }

type CodeSMS struct {
	Phone   string
	Code    string
	Updated int64
}

func (s *CodeSMS) Type() string                    { return "CodeSMS" }
func (s *CodeSMS) ID() string                      { return s.Phone }
func (s *CodeSMS) MarshalData() (string, error)    { return s.Code, nil }
func (s *CodeSMS) UnmarshalData(data string) error { s.Code = data; return nil }
func (s *CodeSMS) UpdatedRef() *int64              { return &s.Updated }
func (s *CodeSMS) Actual(now time.Time) bool {
	return time.Duration(now.Unix()-s.Updated)*time.Second <= 10*time.Minute
}

// Реализация интерфейса webauthn.User
func (u *WebUser) WebAuthnID() []byte                         { return []byte(u.Phone) }
func (u *WebUser) WebAuthnName() string                       { return u.Phone }
func (u *WebUser) WebAuthnDisplayName() string                { return u.Phone }
func (u *WebUser) WebAuthnIcon() string                       { return "" }
func (u *WebUser) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

type ChatBroker struct {
	newClient      chan Pair[chan Message, *ChatAuthorization]
	delClient      chan chan Message
	messages       chan Message
	messageHistory []Message // Хранилище сообщений за последний час
	g              *Gate
	ipReq          chan Pair[string, chan string]
	auth           chan Pair[string, string]
	cam            chan Pair[string, string]
	phoneByMac     chan Pair[string, chan string]
	cameraFile     <-chan string
}

func RePath(h http.Handler, f func(r *http.Request) string) http.Handler {

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := f(r)
		if path == "" {
			h.ServeHTTP(w, r)
			return
		}
		r2 := new(http.Request)
		*r2 = *r
		r2.URL = new(url.URL)
		*r2.URL = *r.URL
		r2.URL.Path = path
		r2.URL.RawPath = path
		h.ServeHTTP(w, r2)
	})
}

func (g *Gate) RegisterGateAppHTTP(mux *http.ServeMux, staticDir string, ipReq chan Pair[string, chan string],
	cameraFile <-chan string) {

	br := &ChatBroker{
		newClient:      make(chan Pair[chan Message, *ChatAuthorization]),
		delClient:      make(chan chan Message),
		messages:       make(chan Message),
		messageHistory: make([]Message, 0),
		g:              g,
		ipReq:          ipReq,
		auth:           make(chan Pair[string, string]),
		cam:            make(chan Pair[string, string], 4),
		phoneByMac:     make(chan Pair[string, chan string]),
		cameraFile:     cameraFile,
	}

	fs := http.FileServer(http.Dir(staticDir))

	noCacheFileServer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Полностью запрещаем кэширование для всех браузеров
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")

		// Удаляем ETag и Last-Modified, чтобы браузер даже не пытался сравнивать версии
		w.Header().Del("ETag")
		w.Header().Del("Last-Modified")

		fs.ServeHTTP(w, r)
	})

	mux.Handle("GET /gate/app/{$}", InitSession(http.StripPrefix("/gate/app", fs), g.Cfg.AppDomain))
	mux.Handle("GET /gate/app/", http.StripPrefix("/gate/app", fs))
	//mux.Handle("GET /gate/app/cam1/{filename...}", http.StripPrefix("/gate/app", RePath(noCacheFileServer,
	mux.Handle("GET /gate/app/cam1.jpg", http.StripPrefix("/gate/app", RePath(noCacheFileServer,
		func(r *http.Request) string {
			if br.cameraAccess(r) {
				//return "/cam1.jpg"
				return ""
			}
			return "/401.jpg"
		})))

	imgPath := filepath.Join(staticDir, "cam1.jpg")

	var err error
	webAuthnConfig, err = webauthn.New(&webauthn.Config{
		RPDisplayName: "Gate",
		RPID:          g.Cfg.SiteDomain,
		RPOrigins: []string{
			"https://" + g.Cfg.SiteDomain,
			"https://" + g.Cfg.AppDomain,
		},
	})
	if err != nil {
		Logger.Fatalf("Ошибка инициализации WebAuthn: %v", err)
		return
	}
	mux.HandleFunc("POST /gate/app/sms/send", br.handleSmsSend)
	mux.HandleFunc("POST /gate/app/sms/verify", br.handleSmsVerify)

	// API Проверки состояния и выхода
	mux.HandleFunc("GET /gate/app/check-session", br.handleCheckSession)
	mux.HandleFunc("POST /gate/app/logout", br.handleLogout)

	// API WebAuthn (Passkeys)
	mux.HandleFunc("POST /gate/app/register/begin", br.handleRegisterBegin)
	mux.HandleFunc("POST /gate/app/register/finish", br.handleRegisterFinish)
	mux.HandleFunc("POST /gate/app/login/begin", br.handleLoginBegin)
	mux.HandleFunc("POST /gate/app/login/finish", br.handleLoginFinish)

	// Главное исполнительное действие
	mux.HandleFunc("POST /gate/app/open", br.handleGateOpen)

	go br.run(g.Abort)

	mux.HandleFunc("POST /gate/app/chat/send", br.handleChatSend)
	mux.HandleFunc("GET /gate/app/chat/stream", br.handleChatStream)

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		Logger.Errorf("fsnotify error: %v", err)
	} else {
		go func() {
			defer watcher.Close()
			for {
				select {
				case event, ok := <-watcher.Events:
					if !ok {
						return
					}
					if event.Name == imgPath && (event.Has(fsnotify.Write) || event.Has(fsnotify.Create)) {
						br.messages <- Message{Kind: msgKindCam}
					}

				case err, ok := <-watcher.Errors:
					if !ok {
						return
					}
					Logger.Errorf("fsnotify %s error: %v", staticDir, err)

				case <-g.Abort:
					return
				}
			}
		}()
		err = watcher.Add(staticDir)
		if err != nil {
			Logger.Errorf("fsnotify add %s error: %v", staticDir, err)
		}
	}
}

func InitSession(h http.Handler, appDomain string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(sessionCookieName); err == nil {
			h.ServeHTTP(w, r)
			return
		}
		token := generateUUID()
		cookie := &http.Cookie{
			Name:     sessionCookieName,
			Value:    token,
			Path:     "/",
			Domain:   appDomain,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			Expires:  time.Now().Add(365 * 24 * time.Hour),
		}
		r.AddCookie(cookie)
		http.SetCookie(w, cookie)

		h.ServeHTTP(w, r)
	})
}

func (b *ChatBroker) getSessionInfo(r *http.Request) (token string, phone string, authorized bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return "", "", false
	}
	s := HTTPSession{Token: cookie.Value}
	ok, _ := b.g.Entities.Load(&s)
	return s.Token, s.Phone, ok
}

func (b *ChatBroker) cameraAccess(r *http.Request) bool {
	token, phone, ok := b.getSessionInfo(r)
	b.cam <- Pair[string, string]{token, phone}
	return ok && b.g.allowedNow(strings.TrimPrefix(phone, "+"))
}

func (b *ChatBroker) handleSmsSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Phone == "" {
		if err != nil {
			Logger.Debugf("handle %s error: %v", r.URL, err)
		}
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	now := time.Now()
	sms := CodeSMS{Phone: normalizePhoneInput(req.Phone)}
	exists, _ := b.g.Entities.Load(&sms)
	if !exists || !sms.Actual(now) {
		sms.Code = generateSMSCode()
		sms.Updated = now.Unix()
	}
	b.g.sendSMS(req.Phone, fmt.Sprintf("%s: введите код подтверждения %s", b.g.Cfg.AppDomain, sms.Code), time.Now().Add(time.Minute))
	w.WriteHeader(http.StatusOK)
	if exists {
		b.g.Entities.Update(&sms)
	} else {
		b.g.Entities.Insert(&sms)
	}
}

func generateSMSCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return fmt.Sprintf("%04d", time.Now().UnixNano()%10000)
	}
	return fmt.Sprintf("%04d", n.Int64())
}

func (b *ChatBroker) handleSmsVerify(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Сессия не инициализирована. Перезагрузите страницу.", http.StatusBadRequest)
		return
	}
	var req struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, "Неверный код", http.StatusUnauthorized)
		return
	}
	phone := normalizePhoneInput(req.Phone)
	sms := CodeSMS{Phone: phone}
	ok, _ := b.g.Entities.Load(&sms)
	if !ok || req.Code != sms.Code {
		http.Error(w, "Неверный код", http.StatusUnauthorized)
		return
	}
	u := WebUser{Phone: phone}
	if ok, _ := b.g.Entities.Load(&u); !ok {
		b.g.Entities.Insert(&u)
	}
	s := HTTPSession{Token: cookie.Value, Phone: normalizePhoneInput(phone)}
	b.g.Entities.Insert(&s)
	w.WriteHeader(http.StatusOK)
	b.auth <- Pair[string, string]{s.Token, s.Phone}

}

func (b *ChatBroker) handleCheckSession(w http.ResponseWriter, r *http.Request) {
	_, phone, authorized := b.getSessionInfo(r)
	if !authorized {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	// Просто возвращаем номер телефона авторизованного пользователя
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"phone": phone,
	})
}

func (b *ChatBroker) handleRegisterBegin(w http.ResponseWriter, r *http.Request) {
	token, phone, authorized := b.getSessionInfo(r)
	if !authorized {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	u := WebUser{Phone: phone}
	b.g.Entities.Load(&u)
	options, sessionData, err := webAuthnConfig.BeginRegistration(&u)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	mu.Lock()
	webauthnCtxDB["reg_"+token] = webauthnEntry{data: sessionData, createdAt: time.Now()}
	mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(options)
}

func (b *ChatBroker) handleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	token, phone, authorized := b.getSessionInfo(r)
	if !authorized {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	mu.Lock()
	sessionData, ok := webauthnCtxDB["reg_"+token]
	mu.Unlock()

	if !ok {
		http.Error(w, "WebAuthn Session Expired", http.StatusBadRequest)
		return
	}
	parsedCredential, err := protocol.ParseCredentialCreationResponse(r)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	u := WebUser{Phone: phone}
	exists, _ := b.g.Entities.Load(&u)
	credential, err := webAuthnConfig.CreateCredential(&u, *sessionData.data, parsedCredential)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	u.Credentials = append(u.Credentials, *credential)
	if exists {
		b.g.Entities.Update(&u)
	} else {
		b.g.Entities.Insert(&u)
	}
	mu.Lock()
	delete(webauthnCtxDB, "reg_"+token)
	mu.Unlock()

	w.WriteHeader(http.StatusOK)
	b.auth <- Pair[string, string]{token, phone}
}

func (b *ChatBroker) handleLoginBegin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Phone == "" {
		if err != nil {
			Logger.Debugf("handle %s error: %v", r.URL, err)
		}
		http.Error(w, "Некорректный запрос. Укажите номер телефона.", http.StatusBadRequest)
		return
	}
	targetUser := WebUser{Phone: normalizePhoneInput(req.Phone)}
	exists, _ := b.g.Entities.Load(&targetUser)
	if !exists || len(targetUser.Credentials) == 0 {
		http.Error(w, "Пользователь не найден или не настроил Passkey", http.StatusNotFound)
		return
	}
	options, sessionData, err := webAuthnConfig.BeginLogin(&targetUser)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	loginStateKey := fmt.Sprintf("log_%d", time.Now().UnixNano())
	mu.Lock()
	webauthnCtxDB[loginStateKey] = webauthnEntry{data: sessionData, createdAt: time.Now()}
	mu.Unlock()

	w.Header().Set("X-Login-State", loginStateKey)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(options)
}

func (b *ChatBroker) handleLoginFinish(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Сессия не инициализирована. Перезагрузите страницу.", http.StatusBadRequest)
		return
	}
	loginStateKey := r.Header.Get("X-Login-State")

	mu.Lock()
	sessionData, ok := webauthnCtxDB[loginStateKey]
	mu.Unlock()

	if !ok {
		http.Error(w, "Временная сессия WebAuthn не найдена или истекла", http.StatusBadRequest)
		return
	}
	parsedCredential, err := protocol.ParseCredentialRequestResponse(r)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, "Ошибка парсинга ответа биометрии: "+err.Error(), http.StatusBadRequest)
		return
	}
	targetUser := WebUser{Phone: string(sessionData.data.UserID)}
	exists, _ := b.g.Entities.Load(&targetUser)
	if !exists {
		http.Error(w, "Пользователь, привязавший этот ключ, больше не существует", http.StatusNotFound)
		return
	}
	// Криптографически проверяем подпись устройства на основе открытого ключа пользователя
	_, err = webAuthnConfig.ValidateLogin(&targetUser, *sessionData.data, parsedCredential)
	if err != nil {
		Logger.Debugf("handle %s error: %v", r.URL, err)
		http.Error(w, "Криптографическая проверка подписи провалена", http.StatusUnauthorized)
		return
	}
	s := HTTPSession{Token: cookie.Value, Phone: targetUser.Phone}
	b.g.Entities.Insert(&s)

	// Подчищаем временные контексты входа
	mu.Lock()
	delete(webauthnCtxDB, loginStateKey)
	mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "success", "phone": targetUser.Phone})

	b.auth <- Pair[string, string]{s.Token, s.Phone}
}

func (b *ChatBroker) handleGateOpen(w http.ResponseWriter, r *http.Request) {
	token, phone, authorized := b.getSessionInfo(r)
	switch {
	case true:
		if !authorized {
			var ok bool
			if phone, ok = b.allowedByPhoneByMac(token); !ok {
				http.Error(w, "Доступ запрещен. Авторизуйтесь.", http.StatusForbidden)
				return
			}
			break
		}
		phone = strings.TrimPrefix(phone, "+")
		ok := b.g.allowedNow(phone)
		if !ok {
			phone, ok = b.allowedByPhoneByMac(token)
		}
		if !ok {
			if _, ok := b.g.Phones()[phone]; ok {
				http.Error(w, "В данный момент у вас не прав на проезд.", http.StatusForbidden)
			} else {
				http.Error(w, "Вы не зарегистрированы в реестре шлагбаума. Обратитесь в правление.", http.StatusForbidden)
			}
			return
		}
	}
	u, ok := b.g.Phones()[phone]
	if !ok {
		http.Error(w, "", http.StatusForbidden)
		Logger.Errorf("assertion error. unreachable code")
		return
	}
	var payload struct {
		TimeMilli int64 `json:"ts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Logger.Errorf("webapp old version Open request: %v", err)
	} else if time.Since(time.UnixMilli(payload.TimeMilli)).Abs() > time.Minute {
		http.Error(w, "Запрос устарел или на телефоне сбито время", http.StatusRequestTimeout)
		return
	}
	b.g.openGate(phone+" web app", "", true)

	ip := r.Header.Get("X-Client-Local-IP")
	if !IsValidIPv4(ip) {
		ip = getClientIP(r)
	}
	b.g.sendSystemNotification(fmt.Sprintf("OPENED by web app %s %s ip: %s", phone, u.name(), ip))

	var ev GateEvent
	if strings.HasPrefix(ip, "10.") {
		ev = GateEvent{Phone: phone, Text: "Шлагбаум открывается... (веб-приложение, от шлагбаума)"}
	} else {
		ev = GateEvent{Phone: phone, Text: "Шлагбаум открывается... (веб-приложение)"}
	}
	b.g.gateEvents <- ev
	b.g.sendUserNotification(ev.Text)
	w.WriteHeader(http.StatusOK)
}

func (b *ChatBroker) allowedByPhoneByMac(token string) (phone string, ok bool) {
	res := make(chan string)
	b.phoneByMac <- Pair[string, chan string]{token, res}
	phone = <-res
	return phone, b.g.allowedNow(phone)
}

func normalizePhoneInput(phone string) string {
	phone = notDigitRE.ReplaceAllString(phone, "")
	if strings.HasPrefix(phone, "8") {
		return "+7" + phone[1:]
	}
	return "+" + phone
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r < '0' || r > '9'
	})
}

func (b *ChatBroker) handleLogout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		s := HTTPSession{Token: cookie.Value}
		b.g.Entities.Delete(&s)
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", Expires: time.Unix(0, 0), HttpOnly: true,
	})
	w.WriteHeader(http.StatusOK)
}

func generateUUID() string {
	uuid := make([]byte, 8)
	_, err := rand.Read(uuid)
	if err == nil {
		return fmt.Sprintf("%x", uuid)
	}
	table := crc64.MakeTable(crc64.ISO)
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(time.Now().UnixNano()))
	checksum := crc64.Checksum(buf, table)
	binary.BigEndian.PutUint64(buf, checksum)
	return fmt.Sprintf("%x", buf)
}

type Message struct {
	Token       string          `json:"-"`
	Phone       string          `json:"-"`
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Text        string          `json:"text"`
	Time        time.Time       `json:"time"`
	Formatted   string          `json:"formatted_time"`
	IsMyMessage bool            `json:"is_my_message"`
	IsHistory   bool            `json:"is_history"`
	Kind        string          `json:"kind"`
	authorized  bool            `json:"-"`
	target      map[string]bool `json:"-"`
}

func (m *Message) isHistorical() bool {
	return m.Kind != msgKindCliCnt && m.Kind != msgKindCam
}

type clientStream struct {
	auth           *ChatAuthorization
	tmpVar         bool
	cameraCnt      int
	lastCameraTime time.Time
}

func (c *clientStream) camera() bool {
	now := time.Now()
	c.cameraCnt++
	if c.cameraCnt == 1 {
		c.lastCameraTime = now
		return true
	}
	if now.Sub(c.lastCameraTime) >= 5*time.Minute {
		c.lastCameraTime = now
		return true
	}
	return false
}

// Запуск брокера в отдельной горутине (вызвать в func main)
func (b *ChatBroker) run(abort chan struct{}) {
	clients := make(map[chan Message]*clientStream)
	auths := make(map[string]*clientStream)
	cleanupTicker := time.NewTicker(1 * time.Minute)
	settingsTicker := time.NewTicker(time.Hour)
	settingsListener := b.g.SettingsPubSub.subscribe()
	bannedTokens := b.loadBannedTokens()
	for {
		select {
		case c := <-b.newClient:
			auth := c.Value
			cli := &clientStream{auth: auth}
			token := auth.token
			clients[c.Key] = cli
			// a0, ok0 := auths[token] prev
			auths[token] = cli
			hasOpenRight := auth.hasOpenRight
			_, banned := bannedTokens[token]
			if !banned && auth.hasTextRight() {
				// При подключении нового клиента (или обновлении страницы)
				// отправляем ему всю сохраненную историю за последний час
				historyCopy := make([]Message, len(b.messageHistory))
				copy(historyCopy, b.messageHistory)
				go func(c chan Message) {
					for _, msg := range historyCopy {
						if msg.Kind == msgKindSys && !hasOpenRight {
							continue
						}
						msg.IsHistory = true
						c <- msg
					}
				}(c.Key)
			}
			sendClientsCounter(clients)

		case ch := <-b.delClient:
			if _, ok := clients[ch]; ok {
				delete(clients, ch)
				close(ch)
				sendClientsCounter(clients)
			}

		case auth := <-b.auth:
			token := auth.Key
			phone := auth.Value
			if phone != "" {
				if c, ok := auths[token]; ok {
					c.auth.phone = phone
					if !c.auth.hasOpenRight {
						c.auth.hasOpenRight = b.g.allowedNow(strings.TrimPrefix(phone, "+"))
					}
				}
			}

		case msg := <-b.messages:
			if msg.Kind == msgKindCam {
				fanoutMessage(clients, msg, func(p *clientStream) bool {
					if !p.auth.hasOpenRight {
						return false
					}
					if _, ok := bannedTokens[p.auth.token]; ok {
						return false
					}
					return true
				})
				continue
			}
			if msg.isHistorical() {
				b.messageHistory = append(b.messageHistory, msg)
			}
			if c, ok := auths[msg.Token]; ok {
				c.auth.deadline = msg.Time.Add(time.Hour)
			}
			_, banned := bannedTokens[msg.Token]
			now := time.Now()
			fanoutMessage(clients, msg, func(p *clientStream) bool {
				if banned {
					return p.auth.token == msg.Token
				}
				if !p.auth.validForMessage(now) {
					return false
				}
				if _, ok := bannedTokens[p.auth.token]; ok {
					return false
				}
				return true
			})

		case filename := <-b.cameraFile:
			msg := Message{Kind: msgKindCam, Text: filename}
			fanoutMessage(clients, msg, func(p *clientStream) bool {
				if !p.auth.hasOpenRight {
					return false
				}
				if _, ok := bannedTokens[p.auth.token]; ok {
					return false
				}
				return true
			})

		case ev := <-b.g.gateEvents:
			now := time.Now()
			phone := ev.Phone
			if phone != "" && !strings.HasPrefix(phone, "+") {
				phone = "+" + phone
			}
			msg := Message{
				Phone:     phone,
				Name:      "System",
				Text:      ev.Text,
				Time:      now,
				Formatted: now.Format("15:04"),
				Kind:      msgKindSys,
			}
			b.messageHistory = append(b.messageHistory, msg)
			fanoutMessage(clients, msg, func(p *clientStream) bool {
				if !p.auth.hasOpenRight {
					return false
				}
				if _, ok := bannedTokens[p.auth.token]; ok {
					return false
				}
				return true
			})

		case <-cleanupTicker.C:
			// Удаляем сообщения старше 1 часа
			now := time.Now()
			validMessages := make([]Message, 0)
			for _, msg := range b.messageHistory {
				if now.Sub(msg.Time) < 1*time.Hour {
					validMessages = append(validMessages, msg)
				}
			}
			b.messageHistory = validMessages
			for _, c := range auths {
				c.tmpVar = false
			}
			for _, c := range clients {
				c.tmpVar = true
			}
			for t, c := range auths {
				if c.tmpVar {
					continue
				}
				delete(auths, t)
			}
			mu.Lock()
			for k, v := range webauthnCtxDB {
				if now.Sub(v.createdAt) > 5*time.Minute {
					delete(webauthnCtxDB, k)
				}
			}
			mu.Unlock()

		case key := <-settingsListener:
			if !strings.HasPrefix(key, gate.BannedHTTPTokens) {
				continue
			}
			bannedTokens = b.loadBannedTokens()

		case <-settingsTicker.C:
			bannedTokens = b.loadBannedTokens()

		case p := <-b.cam:
			token := p.Key
			phone := p.Value
			if c, ok := auths[token]; ok && c.camera() {
				m := fmt.Sprintf("[web app] camera %s", phone)
				b.g.sendSystemNotification(m)
				Logger.Debugf(m)
			}

		case <-abort:
			for ch := range clients {
				close(ch)
			}
			return
		}
	}
}

func (b *ChatBroker) loadBannedTokens() map[string]bool {
	ss, err := b.g.Settings.FindN(gate.BannedHTTPTokens)
	if err != nil {
		return nil
	}
	res := make(map[string]bool)
	for i := range *ss {
		s := &(*ss)[i]
		res[s.Key[len(gate.BannedHTTPTokens):]] = true
	}
	return res
}

func fanoutMessage(clients map[chan Message]*clientStream, msg Message, f func(a *clientStream) bool) {
	for ch, a := range clients {
		if f(a) {
			select {
			case ch <- msg:
			default:
			}
		}
	}
}

func sendClientsCounter(clients map[chan Message]*clientStream) {
	msg := Message{Kind: msgKindCliCnt, Text: fmt.Sprintf("%d", len(clients))}
	fanoutMessage(clients, msg, func(a *clientStream) bool { return true })
}

func (b *ChatBroker) handleChatSend(w http.ResponseWriter, r *http.Request) {
	token, phone, authorized := b.getSessionInfo(r)
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
		if err != nil {
			Logger.Errorf("handle %s error: %v", r.URL, err)
		}
		http.Error(w, "Пустое сообщение", http.StatusBadRequest)
		return
	}
	ip := r.Header.Get("X-Client-Local-IP")
	if !IsValidIPv4(ip) {
		ip = getClientIP(r)
	}
	mac := b.getClientMAC(ip)
	now := time.Now()
	msg := Message{
		ID:         generateUUID(),
		Token:      token,
		Phone:      phone,
		authorized: authorized,
		Text:       req.Text,
		Time:       now,
		Formatted:  now.Format("15:04"),
	}
	b.messages <- msg
	w.WriteHeader(http.StatusOK)
	m := fmt.Sprintf("[web app] message from %s %s ip: %s mac: %s: %s", msg.Token, msg.Phone, ip, mac, msg.Text)
	b.g.sendSystemNotification(m)
	b.g.sendUserNotification(req.Text)
	Logger.Debugf(m)
}

func (b *ChatBroker) getClientMAC(ip string) string {
	if !strings.HasPrefix(ip, "10.") {
		return ""
	}
	ipCh := Pair[string, chan string]{ip, make(chan string)}
	b.ipReq <- ipCh
	select {
	case mac := <-ipCh.Value:
		return mac
	case <-b.g.Abort:
	}
	return ""
}

func (b *ChatBroker) handleChatStream(w http.ResponseWriter, r *http.Request) {
	// Узнаем, какой телефон слушает этот конкретный поток (если авторизован)
	token, currentPhone, _ := b.getSessionInfo(r)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Transfer-Encoding", "chunked")
	w.Header().Set("X-Accel-Buffering", "no")

	localIP := r.URL.Query().Get("local_ip")
	realIP := getClientIP(r)
	mac := ""
	phoneByMAC := ""
	nameByMAC := ""
	hasOpenRight := false
	if IsValidIPv4(localIP) {
		mac = b.getClientMAC(localIP)
	} else {
		localIP = ""
	}
	if mac != "" {
		phoneByMAC = b.g.Cfg.WiFiMACAutoOpenGate[mac]
		nameByMAC = b.g.Cfg.WiFiMacNames[mac]
	}
	if currentPhone != "" {
		hasOpenRight = b.g.allowedNow(strings.TrimPrefix(currentPhone, "+"))
	}
	if !hasOpenRight && phoneByMAC != "" {
		hasOpenRight = b.g.allowedNow(strings.TrimPrefix(phoneByMAC, "+"))
	}
	messageChan := make(chan Message, 128)
	b.newClient <- Pair[chan Message, *ChatAuthorization]{messageChan,
		&ChatAuthorization{token: token, phone: currentPhone, localIP: localIP, realIP: realIP, mac: mac,
			phoneByMAC: phoneByMAC, nameByMAC: nameByMAC, hasOpenRight: hasOpenRight,
			deadline: time.Now().Add(time.Hour)}}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, ": ping\n\n")
	flusher.Flush()

	msg := fmt.Sprintf("[web app] event stream connected for: %s %s ch: %v local ip: %s real ip: %s mac: %s",
		currentPhone, token, messageChan, localIP, realIP, mac)
	b.g.sendSystemNotification(msg)
	Logger.Debugf(msg)

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

Loop:
	for {
		select {
		case msg, ok := <-messageChan:
			if !ok {
				Logger.Debugf("[web app] event stream disconnected for %s %s ch: %v  broker closed dublicated stream channel", currentPhone, token, messageChan)
				return
			}
			if msg.Kind == "" {
				msg.IsMyMessage = token != "" && msg.Token == token || currentPhone != "" && msg.Phone == currentPhone // safe due too we got а copy from channel
				if msg.target[currentPhone] {
					msg.Kind = msgKindMsgPer
				}
				if len(msg.Phone) == 12 && digits(msg.Phone[1:]) {
					msg.Name = msg.Phone[:3] + "*****" + msg.Phone[8:]
				} else if len(msg.Token) >= 4 {
					msg.Name = "Гость " + msg.Token[len(msg.Token)-4:]
				} else {
					msg.Name = "Неизвестный"
				}
			}
			jsonBytes, err := json.Marshal(msg)
			if err != nil {
				Logger.Debugf("[web app] message to %s %s ch: %v error: %v", currentPhone, token, messageChan, err)
				continue
			}
			_, err = fmt.Fprintf(w, "data: %s\n\n", string(jsonBytes))
			if err != nil {
				Logger.Debugf("[web app] event stream disconnected for %s %s ch: %v message whrite error: %v", currentPhone, token, messageChan, err)
				break Loop
			}
			flusher.Flush()
			if msg.Kind != msgKindCam {
				Logger.Debugf("[web app] message sent to %s %s ch: %v - %s", currentPhone, token, messageChan, string(jsonBytes))
			}

		case <-pingTicker.C:
			_, err := fmt.Fprintf(w, ": keepalive ping\n\n")
			if err != nil {
				Logger.Debugf("[web app] event stream disconnected for %s %s ch: %v ping whrite error: %v", currentPhone, token, messageChan, err)
				break Loop
			}
			flusher.Flush()

		case <-r.Context().Done():
			Logger.Debugf("[web app] event stream disconnected for %s %s ch: %v  request context is done", currentPhone, token, messageChan)
			break Loop

		case <-b.g.Abort:
			return
		}
	}
	b.delClient <- messageChan
}

func getClientIP(r *http.Request) string {
	xForwardedFor := r.Header.Get("X-Forwarded-For")
	if xForwardedFor != "" {
		ips := strings.Split(xForwardedFor, ",")
		// Первый IP в списке — это изначальный клиент
		clientIP := strings.TrimSpace(ips[0])
		if clientIP != "" {
			return clientIP
		}
	}
	xRealIP := r.Header.Get("X-Real-IP")
	if xRealIP != "" {
		return xRealIP
	}
	// Если прокси нет, берем IP из прямого сетевого соединения
	// RemoteAddr имеет формат "IP:port" или "[IPv6]:port"
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr // Возвращаем как есть, если не удалось разделить
	}
	return ip
}

func IsValidIPv4(ip string) bool {
	return ipv4Regex.MatchString(ip)
}
