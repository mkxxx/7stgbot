package tgsrv

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AnthonyHewins/gotfy"
	"github.com/mattn/go-shellwords"
	"github.com/spf13/pflag"
)

func (g *Gate) doGateGet(getURL string, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", getURL, nil)
	if err != nil {
		Logger.Errorf("%v", err)
		return err
	}
	req.SetBasicAuth(g.Cfg.Gate.User, g.Cfg.Gate.Pwd)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("GET %q error: %v", getURL, err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		Logger.Errorf("GET %q response: %d", getURL, resp.StatusCode)
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	err = json.NewDecoder(resp.Body).Decode(result)
	if err != nil {
		Logger.Errorf("error unmarshalling relay state %q: %v", getURL, err)
		return err
	}
	return nil
}

func (g *Gate) sendCommandToGate(text string, now time.Time, cmd GateCommand) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	postURL := g.Cfg.GateRelayTextPostURL(g.gateESP32TextSensorName(cmd), url.QueryEscape(text))
	req, err := http.NewRequestWithContext(ctx, "POST", postURL, strings.NewReader(""))
	if err != nil {
		Logger.Errorf("%q: %v", postURL, err)
		return err
	}
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(g.Cfg.Gate.User, g.Cfg.Gate.Pwd)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("error calling gate %q: %v", postURL, err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		Logger.Errorf("error calling gate %q: %d", postURL, resp.StatusCode)
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	Logger.Debugf("%q http %d", text, resp.StatusCode)
	return err
}

func (g *Gate) login(force bool) {
	if force {
		g.PalESPortalUserToken.Store("")
	} else if len(g.PalESPortalUserToken.Load().(string)) != 0 {
		return
	}
	type loginForm struct {
		Username string `json:"username"`
		Password string `json:"password"`
		B        string `json:"b"`
	}
	form := loginForm{Username: g.PalesPortalUser, Password: g.PalesPortalPwd, B: ""}
	jsonData, err := json.Marshal(form)
	if err != nil {
		Logger.Errorf("pal-es login: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", "https://portal.pal-es.com/api1/user/login1", bytes.NewBuffer(jsonData))
	if err != nil {
		Logger.Errorf("pal-es login: %v", err)
		return
	}
	req.Header.Add("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("pal-es login http: %v", err)
		return
	}
	defer resp.Body.Close()
	Logger.Infof("pal-es login http %d", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		return
	}
	var result PalesLoginResp
	err = json.NewDecoder(resp.Body).Decode(&result)
	if err != nil {
		Logger.Errorf("error unmarshalling pal-es login http response: %v", err)
		return
	}
	Logger.Infof("pal-es login %s", result.Msg)
	g.PalESPortalUserToken.Store(result.User.Token)

	err = os.WriteFile(g.PalesTokenFilename, []byte(result.User.Token), 0644)
	if err != nil {
		Logger.Errorf("error writing file %s %v", g.PalesTokenFilename, err)
	}
}

func (g *Gate) loadPalESLogs(timeout time.Duration, strReq string) int {
	token := g.PalESPortalUserToken.Load().(string)
	if len(token) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := parseRequest(strReq, ctx)
	if err != nil {
		Logger.Errorf("%v", err)
		return -1
	}
	req.Header.Set("x-access-token", token)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("pal-es log http: %v", err)
		return -1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		Logger.Infof("pal-es log http %d", resp.StatusCode)
		return resp.StatusCode
	}
	Logger.Debugf("pal-es log http %d", resp.StatusCode)
	var result PalESLog
	err = json.NewDecoder(resp.Body).Decode(&result)
	if err != nil {
		Logger.Errorf("error unmarshalling pal-es log http response: %v", err)
		return -1
	}
	Logger.Debugf("pal-es log %s, %d", result.Msg, len(result.Log.List))
	if len(result.Log.List) == 0 {
		return 0
	}
	var msg strings.Builder
	slices.SortFunc(result.Log.List, func(a, b *PalesLogUser) int {
		return cmp.Compare(a.Tm, b.Tm)
	})
	n := 0
	for _, l := range result.Log.List {
		if g.palesLastLog.Tm > l.Tm {
			continue
		}
		if g.palesLastLog.UserId == l.UserId && g.palesLastLog.Tm == l.Tm && g.palesLastLog.Type == l.Type {
			continue
		}
		n++
		var opened string
		var approved string
		if l.Approved {
			t := l.Time()
			g.updateLastOpenedTime(t)
			g.GateCommands <- &GateCommandAndText{command: OpenedEvent, args: t}
			opened = "OPENED "
		} else {
			approved = fmt.Sprintf("!OK %d", l.Reason)
		}
		sn := ""
		if !strings.HasSuffix(l.UserId, l.Sn) {
			sn = l.Sn
		}
		phone := l.Phone()
		// {"UserId":"","Sn":"","Approved":false,"Type":100,"Tm":1779650919,"Reason":3,"Firstname":"Михаил","Lastname":""}
		if phone == "" {
			phone = g.findPhoneByName(l.Firstname, l.Lastname)
		}
		msg.WriteString(fmt.Sprintf("%s %s %s %s %s %s %s%s %s \n", opened, l.timestamp(), l.typeName(), phone, l.UserId, sn,
			l.Firstname, l.Lastname, approved))
		/*
			if l.Approved {
				lot := time.Unix(0, g.lastOpenedTime.Load())
				if lot.Before(l.Time()) {
					ago := time.Since(l.Time())
					var ev GateEvent
					if ago < 30*time.Second {
						ev = GateEvent{Phone: phone, Text: fmt.Sprintf("Шлагбаум открывается... (PalGate %s)", l.typeName())}
					} else {
						ev = GateEvent{Phone: phone, Text: fmt.Sprintf("Шлагбаум был открыт %s назад (PalGate %s)", ago.Round(time.Second), l.typeName())}
					}
					g.gateEvents <- ev
					g.sendUserNotification(ev.Text)
				}
			}
		*/
		bb, err := json.Marshal(l)
		if err != nil {
			Logger.Debugf("%v", err)
		} else {
			Logger.Debug(string(bb))
		}
		if l.isInet() {
			g.wifiClients <- &PALESLogInfo{Phone: phone, Firstname: l.Firstname, Lastname: l.Lastname, Time: l.Time()}
		}
	}
	if n == 0 {
		return resp.StatusCode
	}
	g.palesLastLog = result.Log.List[len(result.Log.List)-1]
	Logger.Infof("received %d pal-es log records", len(result.Log.List))
	g.sendSystemNotification(msg.String())
	l := g.palesLastLog
	if l.Approved || l.isRemote() || !l.isWeakReason() ||
		time.Since(l.Time()) > 3*time.Minute ||
		time.Since(time.Unix(0, g.lastOpenedTime.Load())) < time.Minute {

		return resp.StatusCode
	}
	phone := l.Phone()
	// {"UserId":"","Sn":"","Approved":false,"Type":100,"Tm":1779650919,"Reason":3,"Firstname":"Михаил","Lastname":""}
	if phone == "" {
		phone = g.findPhoneByName(l.Firstname, l.Lastname)
	}
	if g.allowedNow(phone) {
		g.openGate(phone, "", true)
		g.sendSystemNotification(fmt.Sprintf("OPENED by received log %s  %s", phone, g.userName(phone, "")))
		/*
			ev := GateEvent{Phone: phone, Text: "Шлагбаум открывается... (PalGate log)"}
			g.gateEvents <- ev
			g.sendUserNotification(ev.Text)
		*/
	}
	return resp.StatusCode
}

func (g *Gate) loadPalesTimeGroups() int {
	if g.palEsTimeGroups == nil {
		var tg PalEsTimeGroups
		tg.init()
		g.palEsTimeGroups = &tg
	}
	token := g.PalESPortalUserToken.Load().(string)
	if len(token) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", "https://portal.pal-es.com/api1/device/4G600215575/groups", nil)

	if err != nil {
		Logger.Errorf("%v", err)
		return -1
	}
	req.Header.Add("x-access-token", token)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("pal-es log http: %v", err)
		return -1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		Logger.Infof("pal-es timegroups http %d", resp.StatusCode)
		return resp.StatusCode
	}
	Logger.Debugf("pal-es timegroups http %d", resp.StatusCode)
	var result PalEsTimeGroups
	err = json.NewDecoder(resp.Body).Decode(&result)
	if err != nil {
		Logger.Errorf("error unmarshalling pal-es log http response: %v", err)
		return -1
	}
	result.init()
	g.palEsTimeGroups = &result
	Logger.Debugf("pal-es timegroups %s, %d", result.Msg, len(result.Groups.List))
	return resp.StatusCode
}

func (g *Gate) loadPalesUsers() int {
	token := g.PalESPortalUserToken.Load().(string)
	if len(token) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET",
		"https://portal.pal-es.com/api1/device/4G600215575/users?skip=0&limit=10000&filter=", nil)

	if err != nil {
		Logger.Errorf("%v", err)
		return -1
	}
	req.Header.Add("x-access-token", token)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("pal-es users http: %v", err)
		return -1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		Logger.Infof("pal-es users http %d", resp.StatusCode)
		return resp.StatusCode
	}
	Logger.Debugf("pal-es users http %d", resp.StatusCode)
	var result PalesUsers
	err = json.NewDecoder(resp.Body).Decode(&result)
	if err != nil {
		Logger.Errorf("error unmarshalling pal-es users http response: %v", err)
		return -1
	}
	Logger.Debugf("pal-es users %s, %d", result.Msg, len(result.Users.List))
	g.updatePhones(result.Users.List)
	var records [][]string
	records = append(records, []string{
		"Phone number", "First name", "Last name",
		"Admin", "Linked device", "Output 1",
		"Time group", "Remote control sn", "Dial to open",
		"Dial number (read only)", "Nearby only", "Latch 1",
		"Notes", "TimeGroupId"})
	for _, u := range result.Users.List {
		records = append(records, []string{
			u.Id, u.Firstname, u.Lastname,
			If(u.Admin, "TRUE", "FALSE"), If(u.SecondaryDevice, "TRUE", "FALSE"), If(u.Output1, "TRUE", "FALSE"),
			u.TimeGroupName, "", If(u.DialToOpen, "TRUE", "FALSE"),
			"FALSE", "FALSE", If(u.Output1Latch, "TRUE", "FALSE"),
			"", u.TimeGroupId})
	}
	fileName := filepath.Join(g.CfgDir, "pales_users.csv")
	f, err := os.Create(fileName)
	if err != nil {
		Logger.Errorf("error creating file %s  %v", fileName, err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	err = w.WriteAll(records)
	if err != nil {
		Logger.Errorf("error writing csv to file %s  %v", fileName, err)
	}
	return resp.StatusCode
}


func (g *Gate) sendTelegram(client *http.Client, msg string) {
	if g.Cfg.TelegramUrl == "" {
		return
	}
	formData := url.Values{
		"chat_id": {g.Cfg.TelegramChatId},
		"text":    {msg + time.Now().In(Location).Format(" (2006-01-02 15:04:05)")},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(g.Cfg.TelegramTimeoutSec)*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", g.Cfg.TelegramUrl, strings.NewReader(formData.Encode()))
	if err != nil {
		Logger.Errorf("error calling telegram: %v", err)
		return
	}
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		Logger.Errorf("error calling telegram: %v", err)
	} else {
		defer resp.Body.Close()
	}
}

func (g *Gate) sendingUserNotification(abort chan struct{}) {
	var publisher *gotfy.Publisher
	var err error
	if g.Cfg.NtfyURL != "" {
		serverURL, _ := url.Parse(g.Cfg.NtfyURL)
		publisher, err = gotfy.NewPublisher(serverURL, gotfy.WithAuth("", g.Cfg.NtfyToken))
		if err != nil {
			Logger.Errorf("error NewPublisher: %v", err)
		}
	}
Loop:
	for {
		select {
		case m := <-g.NtfyNotification:
			msg := m.msg
			if publisher == nil {
				if err == nil {
					Logger.Debugf("NTFY: %s", msg)
				} else {
					Logger.Debugf("CAN'T SEND TO ntfy DUE TO PREVIOUS ERROR: %s", msg)
				}
				continue
			}
			if m.user {
				g.sendNtfy(publisher, "7g-events", msg)
			}
			if m.system {
				g.sendNtfy(publisher, "system", msg)
			}

		case <-abort:
			break Loop
		}
	}
}

func (g *Gate) sendNtfy(publisher *gotfy.Publisher, topic, msg string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(g.Cfg.TelegramTimeoutSec)*time.Second)
	defer cancel()
	_, err := publisher.SendMessage(ctx, &gotfy.Message{
		Topic:   topic,
		Message: msg,
	})
	if err != nil {
		Logger.Errorf("ntfy: %s  error: %v", msg, err)
	} else {
		Logger.Infof("ntfy: %s", msg)
	}
}

func parseRequest(strReq string, ctx context.Context) (*http.Request, error) {
	args, err := shellwords.Parse(strReq)
	if err != nil {
		return nil, fmt.Errorf("couldn't parse request %.20s...: %w", strReq, err)
	}
	if len(args) > 0 && args[0] == "curl" {
		args = args[1:]
	}
	fs := pflag.NewFlagSet("curl", pflag.ContinueOnError)
	fs.ParseErrorsAllowlist.UnknownFlags = true // игнорировать незнакомые флаги вроде --compressed

	rawURL := fs.String("url", "", "")
	method := fs.StringP("request", "X", "", "")
	headers := fs.StringArrayP("header", "H", nil, "")
	cookies := fs.StringArrayP("cookie", "b", nil, "")
	data := fs.StringArrayP("data", "d", nil, "")
	dataRaw := fs.StringArray("data-raw", nil, "")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("couldn't parse request %.20s...: %w", strReq, err)
	}
	// Если --url не передан, берём первый позиционный аргумент
	targetURL := *rawURL
	if targetURL == "" && fs.NArg() > 0 {
		targetURL = fs.Arg(0)
	}
	allData := append(*data, *dataRaw...)
	m := *method
	if m == "" {
		if len(allData) > 0 {
			m = http.MethodPost
		} else {
			m = http.MethodGet
		}
	}
	var bodyReader *strings.Reader
	if len(allData) > 0 {
		bodyReader = strings.NewReader(strings.Join(allData, "&"))
	}
	var req *http.Request
	if bodyReader != nil {
		req, err = http.NewRequestWithContext(ctx, m, targetURL, bodyReader)
	} else {
		req, err = http.NewRequestWithContext(ctx, m, targetURL, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't parse request %.20s...: %w", targetURL, err)
	}
	for _, h := range *headers {
		if k, v, ok := strings.Cut(h, ":"); ok {
			req.Header.Add(strings.TrimSpace(k), strings.TrimLeft(v, " \t"))
		} else if strings.HasSuffix(h, ";") {
			req.Header[strings.TrimSuffix(h, ";")] = []string{""}
		}
	}
	for _, c := range *cookies {
		req.Header.Add("Cookie", c)
	}
	return req, nil
}
