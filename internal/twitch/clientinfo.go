package twitch

import "math/rand/v2"

// ClientInfo identifies the Twitch client that requests pretend to come from.
type ClientInfo struct {
	URL       string
	ID        string
	userAgent []string
}

func (c ClientInfo) randomUserAgent() string {
	return c.userAgent[rand.IntN(len(c.userAgent))]
}

var (
	Web = ClientInfo{
		URL: "https://www.twitch.tv",
		ID:  "kimne78kx3ncx6brgo4mv6wki5h1ko",
		userAgent: []string{
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36",
		},
	}
	MobileWeb = ClientInfo{
		URL: "https://m.twitch.tv",
		ID:  "r8s4dac0uhzifbpu9sjdiwzctle17ff",
		userAgent: []string{
			"Mozilla/5.0 (Linux; Android 16) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; SM-A205U) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; SM-A102U) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; SM-G960U) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; SM-N960U) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; LM-Q720) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
			"Mozilla/5.0 (Linux; Android 16; LM-X420) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.8078.54 Mobile Safari/537.36",
		},
	}
	AndroidApp = ClientInfo{
		URL: "https://www.twitch.tv",
		ID:  "kd1unb4b3q4t58fwlpcbzcbnm76a8fp",
		userAgent: []string{
			"Dalvik/2.1.0 (Linux; U; Android 16; SM-S911B Build/TP1A.220624.014) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; U; Android 16; SM-S938B Build/BP2A.250605.031) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; Android 16; SM-X716N Build/UP1A.231005.007) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; U; Android 15; SM-G990B Build/AP3A.240905.015.A2) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; U; Android 15; SM-G970F Build/AP3A.241105.008) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; U; Android 15; SM-A566E Build/AP3A.240905.015.A2) tv.twitch.android.app/31.8.0/3108006",
			"Dalvik/2.1.0 (Linux; U; Android 14; SM-X306B Build/UP1A.231005.007) tv.twitch.android.app/31.8.0/3108006",
		},
	}
	SmartBox = ClientInfo{
		URL: "https://android.tv.twitch.tv",
		ID:  "ue6666qo983tsx6so1t0vnawi233wa",
		userAgent: []string{
			"Mozilla/5.0 (Linux; Android 7.1; Smart Box C1) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36",
		},
	}
)
