package config

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Dest restituisce la destinazione con quell'ID, nil se non esiste.
func (c *Config) Dest(id string) *Storage {
	for i := range c.Destinations {
		if c.Destinations[i].ID == id {
			return &c.Destinations[i]
		}
	}
	return nil
}

// DestName restituisce il nome di una destinazione.
func (c *Config) DestName(id string) string {
	if d := c.Dest(id); d != nil {
		return d.Name
	}
	return "destinazione rimossa"
}

// DestNames restituisce i nomi delle destinazioni indicate.
func (c *Config) DestNames(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, c.DestName(id))
	}
	return out
}

// migrate porta la configurazione al formato con più destinazioni. Quella che
// c'era diventa la prima, usata da tutti i lavori e dall'unità cifrata.
func (c *Config) migrate() bool {
	if c.Version >= 2 {
		return false
	}
	c.Version = 2
	if s := c.OldStorage; s != nil && s.Host != "" && len(c.Destinations) == 0 {
		s.ID, s.Name = MainID, s.Host
		if strings.HasSuffix(s.Host, ".your-storagebox.de") {
			s.Name = "Storage Box"
		}
		c.Destinations = []Storage{*s}
		c.adoptOrphans(MainID)
	}
	c.OldStorage = nil
	return true
}

// adoptOrphans assegna una destinazione a ciò che non ne ha ancora una.
func (c *Config) adoptOrphans(id string) {
	for i := range c.Jobs {
		if len(c.Jobs[i].Destinations) == 0 {
			c.Jobs[i].Destinations = []string{id}
		}
	}
	if c.Vault.Destination == "" {
		c.Vault.Destination = id
	}
}

// PutDestination aggiunge una destinazione (ID vuoto) o ne modifica una.
// Se cambiano host, utente o cartella il repository va ricollegato; se
// cambiano host o porta (serverChanged) va riconfermata l'impronta del server.
func (c *Config) PutDestination(in Storage) (id string, serverChanged bool, err error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.User = strings.TrimSpace(in.User)
	in.Path = strings.TrimSpace(in.Path)
	if in.Port == 0 {
		in.Port = 23
	}
	if in.Compression == "" {
		in.Compression = "auto"
	}
	if in.Name == "" {
		return "", false, errors.New("dai un nome alla destinazione, per esempio «NAS di casa»")
	}
	if len([]rune(in.Name)) > 40 {
		return "", false, errors.New("il nome della destinazione può avere al massimo 40 caratteri")
	}
	if err := in.Validate(); err != nil {
		return "", false, err
	}
	folder := func(s Storage) string {
		return fmt.Sprintf("%s:%d %s %s", strings.ToLower(s.Host), s.Port, s.User, strings.TrimRight(s.Path, "/"))
	}
	for _, d := range c.Destinations {
		if d.ID == in.ID {
			continue
		}
		if strings.EqualFold(d.Name, in.Name) {
			return "", false, fmt.Errorf("c'è già una destinazione che si chiama «%s»", d.Name)
		}
		if folder(d) == folder(in) {
			return "", false, fmt.Errorf("«%s» usa già questa cartella dello stesso server: scegline un'altra", d.Name)
		}
	}
	if v := c.Vault; v.KeyEnc != "" && v.Destination == in.ID && strings.Trim(v.Path, "/") == strings.Trim(in.Path, "/") {
		return "", false, errors.New("in questa cartella c'è l'unità cifrata: usane un'altra per i backup")
	}
	if in.ID == "" {
		if len(c.Destinations) >= MaxDestinations {
			return "", false, fmt.Errorf("puoi avere al massimo %d destinazioni", MaxDestinations)
		}
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		in.ID = fmt.Sprintf("%x", b)
		in.Initialized, in.RepoPasswordEnc, in.HostKeyFingerprint = false, "", ""
		c.Destinations = append(c.Destinations, in)
		if len(c.Destinations) == 1 {
			c.adoptOrphans(in.ID)
		}
		return in.ID, true, nil
	}
	old := c.Dest(in.ID)
	if old == nil {
		return "", false, errors.New("destinazione inesistente")
	}
	in.Initialized, in.RepoPasswordEnc, in.HostKeyFingerprint = old.Initialized, old.RepoPasswordEnc, old.HostKeyFingerprint
	serverChanged = old.Host != in.Host || old.Port != in.Port
	if serverChanged {
		in.HostKeyFingerprint = ""
	}
	if serverChanged || old.User != in.User || old.Path != in.Path {
		in.Initialized, in.RepoPasswordEnc = false, ""
	}
	*old = in
	return in.ID, serverChanged, nil
}

// RemoveDestination toglie una destinazione che non è più usata da nessuno.
// I dati sul server restano.
func (c *Config) RemoveDestination(id string) error {
	if c.Dest(id) == nil {
		return errors.New("destinazione inesistente")
	}
	if c.Vault.Destination == id && c.Vault.Enabled {
		return errors.New("qui c'è l'unità cifrata: prima spostala su un'altra destinazione")
	}
	var used []string
	for _, j := range c.Jobs {
		if slices.Contains(j.Destinations, id) {
			used = append(used, "«"+j.Name+"»")
		}
	}
	if len(used) > 0 {
		return fmt.Errorf("è ancora usata da %s: prima togli la spunta in quei lavori", strings.Join(used, ", "))
	}
	c.Destinations = slices.DeleteFunc(c.Destinations, func(d Storage) bool { return d.ID == id })
	if c.Vault.Destination == id {
		c.Vault.Destination = ""
		if len(c.Destinations) > 0 {
			c.Vault.Destination = c.Destinations[0].ID
		}
	}
	return nil
}

// PutJob controlla un lavoro e lo aggiunge o lo sostituisce.
func (c *Config) PutJob(j Job) error {
	if err := j.Validate(); err != nil {
		return err
	}
	if len(c.Destinations) == 0 {
		return errors.New("aggiungi prima una destinazione")
	}
	// Nell'ordine della configurazione, senza doppioni.
	var ids []string
	for _, d := range c.Destinations {
		if slices.Contains(j.Destinations, d.ID) {
			ids = append(ids, d.ID)
		}
	}
	if len(ids) == 0 {
		return errors.New("scegli almeno una destinazione in cui salvare")
	}
	j.Destinations = ids
	for i := range c.Jobs {
		if c.Jobs[i].ID == j.ID {
			c.Jobs[i] = j
			return nil
		}
	}
	c.Jobs = append(c.Jobs, j)
	return nil
}
