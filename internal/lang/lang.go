// Package lang holds the languages the website and the game messages can use.
package lang

import (
	"fmt"
	"slices"
	"sync/atomic"
	"time"
)

// Codes of the available languages. English is the source text.
var Codes = []string{"en", "de", "es", "fr"}

func Known(code string) bool { return slices.Contains(Codes, code) }

var game atomic.Pointer[string]

// SetGame chooses the language of messages that ordinary players read in game.
func SetGame(code string) {
	if !Known(code) {
		code = "en"
	}
	game.Store(&code)
}

func Game() string {
	if v := game.Load(); v != nil {
		return *v
	}
	return "en"
}

// T fills in one game message. A text without a translation stays English, so a
// missing entry can never hide a message.
func T(english string, args ...any) string {
	if text, ok := messages[Game()][english]; ok {
		english = text
	}
	if len(args) == 0 {
		return english
	}
	return fmt.Sprintf(english, args...)
}

// Length rounds a duration up to one readable unit.
func Length(code string, d time.Duration) string {
	n, one, many := max(int64((d+time.Minute-1)/time.Minute), 1), "minute", "minutes"
	switch {
	case n >= 2*24*60:
		n, one, many = (n+24*60-1)/(24*60), "day", "days"
	case n >= 2*60:
		n, one, many = (n+59)/60, "hour", "hours"
	}
	if n != 1 {
		one = many
	}
	if text, ok := units[code][one]; ok {
		one = text
	}
	return fmt.Sprintf("%d %s", n, one)
}

var units = map[string]map[string]string{
	"de": {"minute": "Minute", "minutes": "Minuten", "hours": "Stunden", "days": "Tage"},
	"es": {"minute": "minuto", "minutes": "minutos", "hours": "horas", "days": "dias"},
	"fr": {"minute": "minute", "minutes": "minutes", "hours": "heures", "days": "jours"},
}

// The game's chat font is not verified for accented letters, so these use plain
// ones only. A test checks that, and that every placeholder is kept.
var messages = map[string]map[string]string{
	"de": {
		"You are muted. Reason: %s":                                                          "Du bist stummgeschaltet. Grund: %s",
		"You are muted for another %s. Reason: %s":                                           "Du bist noch %s stummgeschaltet. Grund: %s",
		"Your name holds characters that are not allowed.":                                   "Dein Name enthaelt unerlaubte Zeichen.",
		"Your name needs at least %d characters.":                                            "Dein Name braucht mindestens %d Zeichen.",
		"You are permanently banned. Reason: %s":                                             "Du bist dauerhaft gebannt. Grund: %s",
		"You are temporarily banned for another %s. Reason: %s":                              "Du bist noch %s gebannt. Grund: %s",
		"You were kicked. Reason: %s":                                                        "Du wurdest gekickt. Grund: %s",
		"Warning for %s: %s":                                                                 "Warnung an %s: %s",
		"Warning (%d of %d) for %s: %s":                                                      "Warnung (%d von %d) an %s: %s",
		"Your name is not allowed on this server. Choose another one.":                       "Dein Name ist auf diesem Server nicht erlaubt. Waehle einen anderen.",
		"The remaining slots are reserved. Try again later.":                                 "Die restlichen Plaetze sind reserviert. Versuche es spaeter noch einmal.",
		"You are not allowed to join this server.":                                           "Du darfst diesen Server nicht betreten.",
		"VPNs are not allowed on this server.":                                               "VPNs sind auf diesem Server nicht erlaubt.",
		"There is no command called %s. Type %s for a list":                                  "Den Befehl %s gibt es nicht. Tippe %s fuer eine Liste",
		"The %s command needs the %s rank":                                                   "Der Befehl %s braucht den Rang %s",
		"Log in first: get a code from My account on the website, then type %s and the code": "Melde dich zuerst an: Hol dir auf der Website unter Mein Konto einen Code und tippe %s und den Code",
		"You cannot send messages while you are muted":                                       "Du kannst nichts senden, solange du stummgeschaltet bist",
		"HiveOps could not do that right now. Try again shortly.":                            "HiveOps konnte das gerade nicht tun. Versuche es gleich noch einmal.",
		"Usage: %s":                                    "Verwendung: %s",
		"Commands:":                                    "Befehle:",
		"No command matches %s":                        "Kein Befehl passt zu %s",
		"This server has not set any rules":            "Dieser Server hat keine Regeln festgelegt",
		"You are %s, @%s, number %d, rank %s":          "Du bist %s, @%s, Nummer %d, Rang %s",
		"%s is still connecting":                       "%s verbindet sich noch",
		"%s has a ping of %d":                          "%s hat einen Ping von %d",
		"No staff are online":                          "Es ist kein Teammitglied online",
		"Online staff:":                                "Team online:",
		"You cannot report yourself":                   "Du kannst dich nicht selbst melden",
		"%s is a bot":                                  "%s ist ein Bot",
		"Camping is not something you can report":      "Campen kann man nicht melden",
		"Thank you, your report was sent to the staff": "Danke, deine Meldung ging an das Team",
		"Private message from %s: %s":                  "Private Nachricht von %s: %s",
		"Message sent to %s":                           "Nachricht an %s gesendet",
		"You have no unread messages":                  "Du hast keine ungelesenen Nachrichten",
		"Message %d of %d from %s, %s ago:":            "Nachricht %d von %d von %s, vor %s:",
		"%d more. Type %s again":                       "Noch %d. Tippe %s noch einmal",
		"The current map is not in the rotation, so the next one is unknown": "Die aktuelle Karte ist nicht in der Rotation, daher ist die naechste unbekannt",
		"The next map is %s":              "Die naechste Karte ist %s",
		"No player here matches %s":       "Kein Spieler hier passt zu %s",
		"Several players match: %s":       "Mehrere Spieler passen: %s",
		"Nobody is in slot %d":            "Auf Platz %d ist niemand",
		"Profile pictures are turned off": "Profilbilder sind ausgeschaltet",
		"Type the email address of your Gravatar picture, or off to remove it": "Tippe die E-Mail-Adresse deines Gravatar-Bildes oder off, um es zu entfernen",
		"Your picture was removed":                              "Dein Bild wurde entfernt",
		"Your picture was saved. It can take an hour to change": "Dein Bild wurde gespeichert. Die Aenderung kann eine Stunde dauern",
	},
	"es": {
		"You are muted. Reason: %s":                                                          "Estas silenciado. Motivo: %s",
		"You are muted for another %s. Reason: %s":                                           "Sigues silenciado durante %s. Motivo: %s",
		"Your name holds characters that are not allowed.":                                   "Tu nombre contiene caracteres no permitidos.",
		"Your name needs at least %d characters.":                                            "Tu nombre necesita al menos %d caracteres.",
		"You are permanently banned. Reason: %s":                                             "Estas baneado de forma permanente. Motivo: %s",
		"You are temporarily banned for another %s. Reason: %s":                              "Sigues baneado durante %s. Motivo: %s",
		"You were kicked. Reason: %s":                                                        "Has sido expulsado. Motivo: %s",
		"Warning for %s: %s":                                                                 "Aviso para %s: %s",
		"Warning (%d of %d) for %s: %s":                                                      "Aviso (%d de %d) para %s: %s",
		"Your name is not allowed on this server. Choose another one.":                       "Tu nombre no esta permitido en este servidor. Elige otro.",
		"The remaining slots are reserved. Try again later.":                                 "Las plazas libres estan reservadas. Vuelve a intentarlo mas tarde.",
		"You are not allowed to join this server.":                                           "No puedes entrar en este servidor.",
		"VPNs are not allowed on this server.":                                               "No se permiten VPN en este servidor.",
		"There is no command called %s. Type %s for a list":                                  "No existe el comando %s. Escribe %s para ver la lista",
		"The %s command needs the %s rank":                                                   "El comando %s necesita el rango %s",
		"Log in first: get a code from My account on the website, then type %s and the code": "Primero identificate: consigue un codigo en Mi cuenta en la web y escribe %s y el codigo",
		"You cannot send messages while you are muted":                                       "No puedes enviar mensajes mientras estas silenciado",
		"HiveOps could not do that right now. Try again shortly.":                            "HiveOps no pudo hacerlo ahora. Vuelve a intentarlo en un momento.",
		"Usage: %s":                                    "Uso: %s",
		"Commands:":                                    "Comandos:",
		"No command matches %s":                        "Ningun comando coincide con %s",
		"This server has not set any rules":            "Este servidor no tiene reglas definidas",
		"You are %s, @%s, number %d, rank %s":          "Eres %s, @%s, numero %d, rango %s",
		"%s is still connecting":                       "%s todavia se esta conectando",
		"%s has a ping of %d":                          "%s tiene un ping de %d",
		"No staff are online":                          "No hay nadie del equipo en linea",
		"Online staff:":                                "Equipo en linea:",
		"You cannot report yourself":                   "No puedes denunciarte a ti mismo",
		"%s is a bot":                                  "%s es un bot",
		"Camping is not something you can report":      "Campear no se puede denunciar",
		"Thank you, your report was sent to the staff": "Gracias, tu denuncia se envio al equipo",
		"Private message from %s: %s":                  "Mensaje privado de %s: %s",
		"Message sent to %s":                           "Mensaje enviado a %s",
		"You have no unread messages":                  "No tienes mensajes sin leer",
		"Message %d of %d from %s, %s ago:":            "Mensaje %d de %d de %s, hace %s:",
		"%d more. Type %s again":                       "Quedan %d. Escribe %s otra vez",
		"The current map is not in the rotation, so the next one is unknown": "El mapa actual no esta en la rotacion, asi que no se sabe cual sigue",
		"The next map is %s":              "El siguiente mapa es %s",
		"No player here matches %s":       "Ningun jugador aqui coincide con %s",
		"Several players match: %s":       "Coinciden varios jugadores: %s",
		"Nobody is in slot %d":            "No hay nadie en el puesto %d",
		"Profile pictures are turned off": "Las fotos de perfil estan desactivadas",
		"Type the email address of your Gravatar picture, or off to remove it": "Escribe el correo de tu imagen de Gravatar, u off para quitarla",
		"Your picture was removed":                              "Se quito tu imagen",
		"Your picture was saved. It can take an hour to change": "Se guardo tu imagen. Puede tardar una hora en cambiar",
	},
	"fr": {
		"You are muted. Reason: %s":                                                          "Tu es muet. Raison : %s",
		"You are muted for another %s. Reason: %s":                                           "Tu es encore muet pendant %s. Raison : %s",
		"Your name holds characters that are not allowed.":                                   "Ton nom contient des caracteres interdits.",
		"Your name needs at least %d characters.":                                            "Ton nom doit contenir au moins %d caracteres.",
		"You are permanently banned. Reason: %s":                                             "Tu es banni definitivement. Raison : %s",
		"You are temporarily banned for another %s. Reason: %s":                              "Tu es encore banni pendant %s. Raison : %s",
		"You were kicked. Reason: %s":                                                        "Tu as ete expulse. Raison : %s",
		"Warning for %s: %s":                                                                 "Avertissement pour %s : %s",
		"Warning (%d of %d) for %s: %s":                                                      "Avertissement (%d sur %d) pour %s : %s",
		"Your name is not allowed on this server. Choose another one.":                       "Ton nom n'est pas autorise sur ce serveur. Choisis-en un autre.",
		"The remaining slots are reserved. Try again later.":                                 "Les places restantes sont reservees. Reessaie plus tard.",
		"You are not allowed to join this server.":                                           "Tu n'as pas le droit de rejoindre ce serveur.",
		"VPNs are not allowed on this server.":                                               "Les VPN ne sont pas autorises sur ce serveur.",
		"There is no command called %s. Type %s for a list":                                  "La commande %s n'existe pas. Tape %s pour voir la liste",
		"The %s command needs the %s rank":                                                   "La commande %s demande le rang %s",
		"Log in first: get a code from My account on the website, then type %s and the code": "Connecte-toi d'abord : prends un code dans Mon compte sur le site, puis tape %s et le code",
		"You cannot send messages while you are muted":                                       "Tu ne peux pas envoyer de messages tant que tu es muet",
		"HiveOps could not do that right now. Try again shortly.":                            "HiveOps n'a pas pu le faire. Reessaie dans un instant.",
		"Usage: %s":                                    "Utilisation : %s",
		"Commands:":                                    "Commandes :",
		"No command matches %s":                        "Aucune commande ne correspond a %s",
		"This server has not set any rules":            "Ce serveur n'a pas defini de regles",
		"You are %s, @%s, number %d, rank %s":          "Tu es %s, @%s, numero %d, rang %s",
		"%s is still connecting":                       "%s est encore en train de se connecter",
		"%s has a ping of %d":                          "%s a un ping de %d",
		"No staff are online":                          "Personne de l'equipe n'est en ligne",
		"Online staff:":                                "Equipe en ligne :",
		"You cannot report yourself":                   "Tu ne peux pas te signaler toi-meme",
		"%s is a bot":                                  "%s est un bot",
		"Camping is not something you can report":      "Camper n'est pas un motif de signalement",
		"Thank you, your report was sent to the staff": "Merci, ton signalement a ete envoye a l'equipe",
		"Private message from %s: %s":                  "Message prive de %s : %s",
		"Message sent to %s":                           "Message envoye a %s",
		"You have no unread messages":                  "Tu n'as pas de message non lu",
		"Message %d of %d from %s, %s ago:":            "Message %d sur %d de %s, il y a %s :",
		"%d more. Type %s again":                       "Encore %d. Tape %s a nouveau",
		"The current map is not in the rotation, so the next one is unknown": "La carte actuelle n'est pas dans la rotation, la suivante est donc inconnue",
		"The next map is %s":              "La prochaine carte est %s",
		"No player here matches %s":       "Aucun joueur ici ne correspond a %s",
		"Several players match: %s":       "Plusieurs joueurs correspondent : %s",
		"Nobody is in slot %d":            "Il n'y a personne a la place %d",
		"Profile pictures are turned off": "Les photos de profil sont desactivees",
		"Type the email address of your Gravatar picture, or off to remove it": "Tape l'adresse e-mail de ton image Gravatar, ou off pour la retirer",
		"Your picture was removed":                              "Ton image a ete retiree",
		"Your picture was saved. It can take an hour to change": "Ton image a ete enregistree. Le changement peut prendre une heure",
	},
}
