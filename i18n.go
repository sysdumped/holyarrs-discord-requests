package main

import "fmt"

// texts holds every line the bot writes, in English and Italian.
var texts = map[string]map[string]string{
	"en": {
		"cmd.movie": "movie", "cmd.movie.desc": "Search for a movie and request it",
		"cmd.show": "show", "cmd.show.desc": "Search for a TV show and request it",
		"cmd.music": "music", "cmd.music.desc": "Search for an artist and request their music",
		"cmd.requests": "requests", "cmd.requests.desc": "Your requests and where they stand",
		"cmd.link": "link", "cmd.link.desc": "Link the bot to a HolyArrs account (server managers)",
		"opt.title": "title", "opt.title.desc": "The name to search for",
		"opt.artist": "artist", "opt.artist.desc": "The artist to search for",

		"wrong_channel":      "Requests are made in <#%s>.",
		"no_role":            "You need the <@&%s> role to make requests.",
		"not_linked":         "The bot is not linked to HolyArrs yet. A server manager runs /link to set it up.",
		"searching":          "Searching…",
		"nothing":            "Nothing found for **%s**.",
		"pick":               "Results for **%s**. Pick one:",
		"pick_artist":        "Artists for **%s**. Pick one:",
		"error":              "Something went wrong: %s",
		"busy":               "HolyArrs' title search is slow or down right now. Try again in a few minutes.",
		"in_library":         "Already in the library.",
		"never_add":          "This title is on HolyArrs' never-add list.",
		"asked":              "Already requested: %s.",
		"not_asked":          "Not requested yet.",
		"request":            "Request",
		"whole_artist":       "Everything by this artist",
		"pick_album":         "Request everything, or pick one album:",
		"pick_missing_album": "This artist is in the library. Pick an album you don't have yet:",
		"all_in_library":     "Every album of this artist is already in the library.",
		"artist_in_library":  "In the library; albums you don't have can be requested.",
		"done":               "Requested **%s**: %s.",
		"joined":             "Someone had already asked for **%s**; your request was added: %s.",
		"already":            "You had already asked for **%s**: %s.",
		"limit":              "You reached the weekly request limit for this kind. Try again after %s.",
		"refused":            "HolyArrs refused the request: %s",
		"none_yet":           "You have not made any requests with this bot yet.",
		"mine":               "Your latest requests:",
		"state_waiting":      "waiting",
		"state_closed":       "closed (turned down or removed)",
		"state_library":      "in the library",
		"state_done":         "available",
		"available":          "<@%s> **%s** is now available.",
		"linked":             "The bot makes requests as HolyArrs user %d. To change it, that person removes the link under My account, Linked plugins.",
		"link_code":          "In HolyArrs, sign in as the account requests should be made for, open **My account → Linked plugins** and enter this code:\n```%s```It expires <t:%d:R>.",
		"no_permissions":     "Only server managers can link the bot.",
	},
	"it": {
		"cmd.movie": "film", "cmd.movie.desc": "Cerca un film e richiedilo",
		"cmd.show": "serie", "cmd.show.desc": "Cerca una serie TV e richiedila",
		"cmd.music": "musica", "cmd.music.desc": "Cerca un artista e richiedi la sua musica",
		"cmd.requests": "richieste", "cmd.requests.desc": "Le tue richieste e il loro stato",
		"cmd.link": "collega", "cmd.link.desc": "Collega il bot a un account HolyArrs (gestori del server)",
		"opt.title": "titolo", "opt.title.desc": "Il nome da cercare",
		"opt.artist": "artista", "opt.artist.desc": "L'artista da cercare",

		"wrong_channel":      "Le richieste si fanno in <#%s>.",
		"no_role":            "Serve il ruolo <@&%s> per fare richieste.",
		"not_linked":         "Il bot non è ancora collegato a HolyArrs. Un gestore del server usa /collega per configurarlo.",
		"searching":          "Cerco…",
		"nothing":            "Nessun risultato per **%s**.",
		"pick":               "Risultati per **%s**. Scegline uno:",
		"pick_artist":        "Artisti per **%s**. Scegline uno:",
		"error":              "Qualcosa è andato storto: %s",
		"busy":               "La ricerca dei titoli di HolyArrs è lenta o non disponibile in questo momento. Riprova tra qualche minuto.",
		"in_library":         "È già in libreria.",
		"never_add":          "Questo titolo è nella lista \"mai aggiungere\" di HolyArrs.",
		"asked":              "Già richiesto: %s.",
		"not_asked":          "Non ancora richiesto.",
		"request":            "Richiedi",
		"whole_artist":       "Tutto di questo artista",
		"pick_album":         "Richiedi tutto, oppure scegli un album:",
		"pick_missing_album": "Questo artista è già in libreria. Scegli un album che non hai ancora:",
		"all_in_library":     "Tutti gli album di questo artista sono già in libreria.",
		"artist_in_library":  "In libreria; si possono richiedere gli album che mancano.",
		"done":               "Richiesto **%s**: %s.",
		"joined":             "Qualcuno aveva già chiesto **%s**; la tua richiesta è stata aggiunta: %s.",
		"already":            "Avevi già chiesto **%s**: %s.",
		"limit":              "Hai raggiunto il limite settimanale di richieste per questo tipo. Riprova dopo %s.",
		"refused":            "HolyArrs ha rifiutato la richiesta: %s",
		"none_yet":           "Non hai ancora fatto richieste con questo bot.",
		"mine":               "Le tue ultime richieste:",
		"state_waiting":      "in attesa",
		"state_closed":       "chiusa (rifiutata o rimossa)",
		"state_library":      "in libreria",
		"state_done":         "disponibile",
		"available":          "<@%s> **%s** è ora disponibile.",
		"linked":             "Il bot fa le richieste come utente HolyArrs %d. Per cambiarlo, quella persona rimuove il collegamento in My account, Linked plugins.",
		"link_code":          "In HolyArrs, entra con l'account a cui intestare le richieste, apri **My account → Linked plugins** e inserisci questo codice:\n```%s```Scade <t:%d:R>.",
		"no_permissions":     "Solo i gestori del server possono collegare il bot.",
	},
}

// tr writes the line key in the bot's language.
type tr string

func (t tr) f(key string, args ...any) string {
	s, ok := texts[string(t)][key]
	if !ok {
		s = texts["en"][key]
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}
