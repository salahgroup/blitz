//go:build windows

package app

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"blitz/internal/client"
	"blitz/internal/proto"
)

func french(err error) string {
	var ours badRequest
	if errors.As(err, &ours) {
		return ours.msg
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(low, s) {
				return true
			}
		}
		return false
	}
	var dns *net.DNSError
	var nerr net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return "annulé"
	case errors.Is(err, client.ErrAuth):
		return "le serveur refuse le jeton"
	case has("fingerprint mismatch"):
		return "le certificat du serveur n'est pas celui attendu : connexion refusée par sécurité"
	case errors.As(err, &dns):
		return "adresse introuvable : " + dns.Name
	case errors.Is(err, windows.WSAECONNREFUSED), has("refused by the server"):
		return "connexion refusée : le serveur Blitz est-il lancé, sur ce port ?"
	case errors.As(err, &nerr) && nerr.Timeout(), has("deadline exceeded", "did not properly respond"):
		return "le serveur ne répond pas (adresse, port ou pare-feu ?)"
	case has("first record does not look like a tls"):
		return "ce port ne répond pas en Blitz"
	case has("commands are disabled"):
		return "les commandes sont désactivées sur ce serveur (réinstalle-le avec BLITZ_EXEC=1)"
	case errors.Is(err, os.ErrPermission), has("permission denied", "access is denied", "accès refusé"):
		return "accès refusé"
	case errors.Is(err, windows.ERROR_DISK_FULL), has("no space left"):
		return "disque plein"
	case has("system folder is protected"):
		return "dossier système protégé : le supprimer ou le déplacer casserait le serveur"
	case has("link placed by another user"):
		return "ce lien a été posé par un autre utilisateur du serveur et mène à des fichiers qui ne sont pas à lui : refusé par sécurité"
	case has("directory not empty"):
		return "le dossier n'est pas vide"
	case errors.Is(err, os.ErrNotExist), has("no such file", "cannot find the", "est introuvable"):
		return "introuvable"
	case has("read-only file system"):
		return "ce dossier est en lecture seule pour le serveur Blitz"
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
		return "fichier utilisé par un autre programme"
	case has("endless list"):
		return "le serveur a envoyé une liste anormalement longue"
	case has("transfer is too large"):
		return "transfert trop gros : envoie-le en plusieurs fois"
	case has("arrived damaged"):
		return "le fichier de mise à jour est abîmé : rien n'a été installé, réessaie"
	case has("does not start on this server"):
		return "la nouvelle version ne démarre pas sur ce serveur : rien n'a été changé"
	case has("does not answer yet"):
		return "le serveur a été mis à jour mais ne répond pas encore : réessaie dans une minute"
	case has("cannot update itself"):
		return "ce serveur ne peut pas se mettre à jour seul"
	case has("temporary file was replaced"):
		return "le serveur a redémarré pendant l'envoi, ou un autre programme a touché au fichier temporaire : relance le transfert"
	case has("upload is incomplete"):
		return "envoi incomplet : l'ancien fichier a été conservé"
	case has("server is too old"):
		return "le serveur Blitz est trop ancien pour cette option : mets-le à jour"
	case has("source folder is empty"):
		return "le dossier à envoyer est vide : rien n'a été supprimé"
	case has("delete a whole system"):
		return "cela supprimerait tout le système du serveur : refusé. Choisis un dossier précis"
	case has("not a regular file"):
		return "ce n'est pas un fichier normal"
	case has("changed while", "changed during"):
		return "le fichier a changé pendant le transfert"
	case has("not allowed on this computer"):
		return "nom de fichier impossible sous Windows"
	case errors.Is(err, windows.WSAEHOSTUNREACH), errors.Is(err, windows.WSAENETUNREACH):
		return "serveur injoignable : vérifie ta connexion internet"
	case !proto.IsRemote(err) && errors.As(err, &op), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		!proto.IsRemote(err) && has("forcibly closed", "connection reset", "closed network", "aborted by"):
		return "connexion perdue"
	}
	return strings.TrimPrefix(msg, "remote: ")
}
