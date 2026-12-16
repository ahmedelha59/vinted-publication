package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Mode "vinted" : prépare les annonces (fiches + photos + page HTML avec boutons copier).
// Aucune connexion à Vinted : la mise en ligne reste manuelle (CGU).

type Annonce struct {
	ID, Titre, Description, Marque, Taille, Etat, Categorie, Couleur, Matiere string
	Prix, PrixAchat, PrixVendu                                                float64
	DateMiseEnLigne, DateVente                                                string
	Photos                                                                    []string // chemins source
	PhotosOut                                                                 []string // chemins relatifs dans la sortie
	Dossier                                                                   string
	Publiee                                                                   bool
	Erreurs                                                                   []string
}

func vintedMain(args []string) {
	fs := flag.NewFlagSet("vinted", flag.ExitOnError)
	csvPath := fs.String("csv", "annonces.csv", "CSV des annonces")
	photosDir := fs.String("photos", "photos", "dossier contenant les photos")
	out := fs.String("out", "sortie", "dossier de sortie")
	delim := fs.String("delimiter", "", "séparateur CSV (auto: , ou ;)")
	stats := fs.Bool("stats", false, "affiche le bilan des ventes (colonnes date_vente, prix_vendu…)")
	export := fs.String("export", "", "avec -stats : dossier où écrire stats-marques.csv et stats-categories.csv")
	state := fs.String("state", "vinted-publiees.json", "suivi des annonces mises en ligne")
	done := fs.String("done", "", "marquer des annonces comme publiées : -done 3,4")
	fs.Parse(args)

	st, err := LoadState(*state)
	if err != nil {
		log.Fatal(err)
	}
	if *done != "" {
		for _, id := range strings.Split(*done, ",") {
			if id = strings.TrimSpace(id); id != "" {
				if err := st.Add(id, ""); err != nil {
					log.Fatal(err)
				}
				log.Printf("annonce %s marquée publiée", id)
			}
		}
		return
	}

	annonces, err := lireAnnonces(*csvPath, *delim)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}

	if *stats {
		afficherStats(annonces)
		parMarque := calculerGroupes(annonces, func(a Annonce) string { return a.Marque })
		parCategorie := calculerGroupes(annonces, func(a Annonce) string { return a.Categorie })
		afficherGroupes("Marque", parMarque)
		afficherGroupes("Catégorie", parCategorie)
		if *export != "" {
			fmt.Println()
			if err := exporterStats(*export, parMarque, parCategorie); err != nil {
				log.Fatal(err)
			}
		}
		return
	}

	var nbOK, nbErr, nbPub int
	for i := range annonces {
		a := &annonces[i]
		a.Publiee = st.Has(a.ID)
		if a.Publiee {
			nbPub++
		}
		valider(a, *photosDir)
		if len(a.Erreurs) > 0 {
			nbErr++
			log.Printf("[%s] %s : %s", a.ID, a.Titre, strings.Join(a.Erreurs, " ; "))
		} else {
			nbOK++
		}
		if err := preparerDossier(a, *photosDir, *out); err != nil {
			log.Printf("[%s] dossier : %v", a.ID, err)
		}
	}
	if err := ecrireHTML(annonces, filepath.Join(*out, "index.html")); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d annonces prêtes, %d à corriger, %d déjà publiées → ouvre %s",
		nbOK, nbErr, nbPub, filepath.Join(*out, "index.html"))
}

func lireAnnonces(path, delim string) ([]Annonce, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if delim == "" { // auto-détection sur la 1re ligne (Excel FR = ;)
		first := strings.SplitN(text, "\n", 2)[0]
		delim = ","
		if strings.Count(first, ";") > strings.Count(first, ",") {
			delim = ";"
		}
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = []rune(delim)[0]
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("csv: %w", err)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("csv vide")
	}
	idx := map[string]int{}
	for i, h := range rows[0] {
		idx[strings.ToLower(strings.TrimSpace(h))] = i
	}
	get := func(row []string, col string) string {
		if i, ok := idx[col]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	var out []Annonce
	for n, row := range rows[1:] {
		a := Annonce{
			ID: get(row, "id"), Titre: get(row, "titre"), Description: get(row, "description"),
			Marque: get(row, "marque"), Taille: get(row, "taille"), Etat: get(row, "etat"),
			Categorie: get(row, "categorie"), Couleur: get(row, "couleur"), Matiere: get(row, "matiere"),
			DateMiseEnLigne: get(row, "date_mise_en_ligne"), DateVente: get(row, "date_vente"),
		}
		for col, dst := range map[string]*float64{"prix_achat": &a.PrixAchat, "prix_vendu": &a.PrixVendu} {
			if v := strings.NewReplacer(",", ".", "€", "", " ", "").Replace(get(row, col)); v != "" {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					*dst = f
				} else {
					a.Erreurs = append(a.Erreurs, col+" illisible: "+get(row, col))
				}
			}
		}
		if a.ID == "" {
			a.ID = strconv.Itoa(n + 1)
		}
		prix := strings.NewReplacer(",", ".", "€", "", " ", "").Replace(get(row, "prix"))
		if prix != "" {
			if p, err := strconv.ParseFloat(prix, 64); err == nil {
				a.Prix = p
			} else {
				a.Erreurs = append(a.Erreurs, "prix illisible: "+get(row, "prix"))
			}
		}
		for _, p := range strings.Split(get(row, "photos"), "|") {
			if p = strings.TrimSpace(p); p != "" {
				a.Photos = append(a.Photos, p)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func valider(a *Annonce, photosDir string) {
	if a.Titre == "" {
		a.Erreurs = append(a.Erreurs, "titre manquant")
	}
	if a.Description == "" {
		a.Erreurs = append(a.Erreurs, "description manquante")
	}
	if a.Prix <= 0 {
		a.Erreurs = append(a.Erreurs, "prix manquant ou nul")
	}
	if len(a.Photos) == 0 {
		a.Erreurs = append(a.Erreurs, "aucune photo")
	}
	for _, p := range a.Photos {
		if _, err := os.Stat(filepath.Join(photosDir, p)); err != nil {
			a.Erreurs = append(a.Erreurs, "photo introuvable: "+p)
		}
	}
}

func preparerDossier(a *Annonce, photosDir, out string) error {
	a.Dossier = fmt.Sprintf("%s-%s", a.ID, slug(a.Titre))
	dir := filepath.Join(out, a.Dossier)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	a.PhotosOut = nil
	for i, p := range a.Photos {
		src := filepath.Join(photosDir, p)
		name := fmt.Sprintf("%02d%s", i+1, strings.ToLower(filepath.Ext(p)))
		if err := copierFichier(src, filepath.Join(dir, name)); err != nil {
			continue // déjà signalé par valider
		}
		a.PhotosOut = append(a.PhotosOut, filepath.ToSlash(filepath.Join(a.Dossier, name)))
	}
	return os.WriteFile(filepath.Join(dir, "annonce.txt"), []byte(fiche(a)), 0o644)
}

func fiche(a *Annonce) string {
	var b strings.Builder
	fmt.Fprintf(&b, "TITRE : %s\n\nDESCRIPTION :\n%s\n\n", a.Titre, a.Description)
	for _, kv := range [][2]string{{"CATÉGORIE", a.Categorie}, {"MARQUE", a.Marque}, {"TAILLE", a.Taille},
		{"ÉTAT", a.Etat}, {"COULEUR", a.Couleur}, {"MATIÈRE", a.Matiere}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s : %s\n", kv[0], kv[1])
		}
	}
	fmt.Fprintf(&b, "PRIX : %s €\nPHOTOS : %d (dans l'ordre 01, 02…)\n", prixFR(a.Prix), len(a.PhotosOut))
	return b.String()
}

func prixFR(p float64) string {
	return strings.Replace(strconv.FormatFloat(p, 'f', 2, 64), ".", ",", 1)
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	t := norm.NFD.String(strings.ToLower(s))
	t = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, t)
	t = strings.Trim(nonAlnum.ReplaceAllString(t, "-"), "-")
	if len(t) > 40 {
		t = strings.TrimRight(t[:40], "-")
	}
	if t == "" {
		t = "annonce"
	}
	return t
}

func copierFichier(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	o, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(o, in); err != nil {
		o.Close()
		return err
	}
	return o.Close()
}

var pageTpl = template.Must(template.New("p").Funcs(template.FuncMap{"prix": prixFR}).Parse(`<!DOCTYPE html>
<html lang="fr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Annonces Vinted à publier</title>
<style>
body{font-family:system-ui,sans-serif;max-width:900px;margin:2rem auto;padding:0 1rem;background:#f6f6f4;color:#222}
h1{font-size:1.4rem}.card{background:#fff;border-radius:10px;padding:1rem 1.2rem;margin:1rem 0;box-shadow:0 1px 3px #0001}
.card.done{opacity:.45}.err{background:#fde8e8;color:#9b1c1c;padding:.5rem .8rem;border-radius:6px;margin:.5rem 0}
.row{display:flex;gap:.6rem;align-items:flex-start;margin:.35rem 0}.row b{min-width:95px;font-size:.85rem;color:#666;padding-top:.3rem}
.val{flex:1;white-space:pre-wrap;padding:.3rem .5rem;background:#fafafa;border-radius:5px}
button{border:1px solid #ccc;background:#fff;border-radius:5px;padding:.25rem .6rem;cursor:pointer}button.ok{background:#09b1ba;color:#fff;border-color:#09b1ba}
.photos{display:flex;gap:.4rem;flex-wrap:wrap;margin:.6rem 0}.photos img{width:90px;height:90px;object-fit:cover;border-radius:6px}
.top{display:flex;justify-content:space-between;align-items:center}
</style></head><body>
<h1>Annonces à publier ({{len .}})</h1>
<p>Ouvre <a href="https://www.vinted.fr/items/new" target="_blank" rel="noopener">vinted.fr/items/new</a>, glisse les photos du dossier, puis copie chaque champ. Coche « Publiée » une fois en ligne.</p>
{{range .}}
<div class="card{{if .Publiee}} done{{end}}" id="a{{.ID}}">
 <div class="top"><strong>#{{.ID}} — {{.Titre}}</strong>
  <label><input type="checkbox" data-id="{{.ID}}" {{if .Publiee}}checked{{end}}> Publiée</label></div>
 {{if .Erreurs}}<div class="err">À corriger : {{range $i,$e := .Erreurs}}{{if $i}} · {{end}}{{$e}}{{end}}</div>{{end}}
 <div class="photos">{{range .PhotosOut}}<img src="{{.}}" alt="">{{end}}</div>
 <div class="row"><b>Dossier</b><div class="val">{{.Dossier}}/</div></div>
 <div class="row"><b>Titre</b><div class="val">{{.Titre}}</div><button>Copier</button></div>
 <div class="row"><b>Description</b><div class="val">{{.Description}}</div><button>Copier</button></div>
 {{if .Categorie}}<div class="row"><b>Catégorie</b><div class="val">{{.Categorie}}</div></div>{{end}}
 {{if .Marque}}<div class="row"><b>Marque</b><div class="val">{{.Marque}}</div><button>Copier</button></div>{{end}}
 {{if .Taille}}<div class="row"><b>Taille</b><div class="val">{{.Taille}}</div></div>{{end}}
 {{if .Etat}}<div class="row"><b>État</b><div class="val">{{.Etat}}</div></div>{{end}}
 {{if .Couleur}}<div class="row"><b>Couleur</b><div class="val">{{.Couleur}}</div></div>{{end}}
 {{if .Matiere}}<div class="row"><b>Matière</b><div class="val">{{.Matiere}}</div></div>{{end}}
 <div class="row"><b>Prix</b><div class="val">{{prix .Prix}}</div><button>Copier</button></div>
</div>{{end}}
<script>
document.querySelectorAll('.row button').forEach(b=>b.onclick=async()=>{
  const t=b.previousElementSibling.innerText;
  try{await navigator.clipboard.writeText(t)}catch(e){const x=document.createElement('textarea');x.value=t;document.body.append(x);x.select();document.execCommand('copy');x.remove()}
  b.textContent='Copié ✓';b.classList.add('ok');setTimeout(()=>{b.textContent='Copier';b.classList.remove('ok')},1200)});
document.querySelectorAll('input[data-id]').forEach(c=>{
  const k='vinted-pub-'+c.dataset.id; if(localStorage.getItem(k)==='1')c.checked=true;
  const upd=()=>c.closest('.card').classList.toggle('done',c.checked); upd();
  c.onchange=()=>{localStorage.setItem(k,c.checked?'1':'0');upd()}});
</script></body></html>`))

func ecrireHTML(annonces []Annonce, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return pageTpl.Execute(f, annonces)
}

func parseDate(v string) (time.Time, bool) {
	for _, l := range []string{"2006-01-02", "02/01/2006", "2/1/2006"} {
		if t, err := time.Parse(l, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// afficherStats : bilan des ventes pour tester le modèle (CA, marge, délai, remise).
func afficherStats(annonces []Annonce) {
	var vendues, enVente int
	var ca, marge, achatVendu, remise float64
	var delais []float64
	var nbRemise int
	for _, a := range annonces {
		if a.PrixVendu <= 0 && a.DateVente == "" {
			enVente++
			continue
		}
		vendues++
		ca += a.PrixVendu
		if a.PrixAchat > 0 {
			marge += a.PrixVendu - a.PrixAchat
			achatVendu += a.PrixAchat
		}
		if a.Prix > 0 && a.PrixVendu > 0 {
			remise += (a.Prix - a.PrixVendu) / a.Prix * 100
			nbRemise++
		}
		d1, ok1 := parseDate(a.DateMiseEnLigne)
		d2, ok2 := parseDate(a.DateVente)
		if ok1 && ok2 && !d2.Before(d1) {
			delais = append(delais, d2.Sub(d1).Hours()/24)
		}
	}
	total := vendues + enVente
	fmt.Printf("Annonces : %d (%d vendues, %d en vente)\n", total, vendues, enVente)
	if total > 0 {
		fmt.Printf("Taux de vente : %.0f %%\n", float64(vendues)/float64(total)*100)
	}
	if vendues == 0 {
		fmt.Println("Aucune vente enregistrée : remplis date_vente et prix_vendu dans le CSV.")
		return
	}
	fmt.Printf("Chiffre d'affaires : %s €\n", prixFR(ca))
	if achatVendu > 0 {
		fmt.Printf("Marge (prix_vendu - prix_achat) : %s € (%.0f %% du prix d'achat)\n", prixFR(marge), marge/achatVendu*100)
	}
	if nbRemise > 0 {
		fmt.Printf("Remise moyenne vs prix affiché : %.0f %%\n", remise/float64(nbRemise))
	}
	if len(delais) > 0 {
		var sum float64
		for _, d := range delais {
			sum += d
		}
		fmt.Printf("Délai moyen de vente : %.1f jours (sur %d ventes)\n", sum/float64(len(delais)), len(delais))
	}
}

type ligneStats struct {
	Nom                   string
	Total, Vendues        int
	CA, Marge, DelaiSomme float64
	NbDelai               int
}

func (l ligneStats) delai() (float64, bool) {
	if l.NbDelai == 0 {
		return 0, false
	}
	return l.DelaiSomme / float64(l.NbDelai), true
}

// calculerGroupes : stats regroupées par clé (marque, catégorie…), triées par ventes puis marge.
func calculerGroupes(annonces []Annonce, cle func(Annonce) string) []ligneStats {
	groupes := map[string]*ligneStats{}
	for _, a := range annonces {
		k := cle(a)
		if k == "" {
			k = "(non renseigné)"
		}
		g := groupes[k]
		if g == nil {
			g = &ligneStats{Nom: k}
			groupes[k] = g
		}
		g.Total++
		if a.PrixVendu <= 0 && a.DateVente == "" {
			continue
		}
		g.Vendues++
		g.CA += a.PrixVendu
		if a.PrixAchat > 0 {
			g.Marge += a.PrixVendu - a.PrixAchat
		}
		d1, ok1 := parseDate(a.DateMiseEnLigne)
		d2, ok2 := parseDate(a.DateVente)
		if ok1 && ok2 && !d2.Before(d1) {
			g.DelaiSomme += d2.Sub(d1).Hours() / 24
			g.NbDelai++
		}
	}
	out := make([]ligneStats, 0, len(groupes))
	for _, g := range groupes {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Vendues != b.Vendues {
			return a.Vendues > b.Vendues
		}
		if a.Marge != b.Marge {
			return a.Marge > b.Marge
		}
		return a.Nom < b.Nom
	})
	return out
}

func afficherGroupes(titre string, lignes []ligneStats) {
	fmt.Printf("\nPar %s\n", strings.ToLower(titre))
	fmt.Printf("%-32s %8s %8s %10s %10s %8s\n", titre, "Annonces", "Vendues", "CA (€)", "Marge (€)", "Délai (j)")
	for _, g := range lignes {
		nom := g.Nom
		if r := []rune(nom); len(r) > 32 {
			nom = string(r[:31]) + "…"
		}
		delai := "-"
		if d, ok := g.delai(); ok {
			delai = fmt.Sprintf("%.1f", d)
		}
		fmt.Printf("%-32s %8d %8d %10s %10s %8s\n", nom, g.Total, g.Vendues, prixFR(g.CA), prixFR(g.Marge), delai)
	}
}

// exporterStats écrit 2 CSV prêts pour Excel FR (séparateur ;, virgule décimale, BOM UTF-8).
func exporterStats(dir string, parMarque, parCategorie []ligneStats) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, e := range []struct {
		fichier, titre string
		lignes         []ligneStats
	}{
		{"stats-marques.csv", "marque", parMarque},
		{"stats-categories.csv", "categorie", parCategorie},
	} {
		path := filepath.Join(dir, e.fichier)
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		f.WriteString("\ufeff")
		w := csv.NewWriter(f)
		w.Comma = ';'
		w.Write([]string{e.titre, "annonces", "vendues", "taux_vente_pct", "ca", "marge", "delai_moyen_jours"})
		for _, g := range e.lignes {
			taux, delai := "", ""
			if g.Total > 0 {
				taux = fmt.Sprintf("%.0f", float64(g.Vendues)/float64(g.Total)*100)
			}
			if d, ok := g.delai(); ok {
				delai = strings.Replace(fmt.Sprintf("%.1f", d), ".", ",", 1)
			}
			w.Write([]string{g.Nom, strconv.Itoa(g.Total), strconv.Itoa(g.Vendues), taux, prixFR(g.CA), prixFR(g.Marge), delai})
		}
		w.Flush()
		err = w.Error()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		log.Printf("exporté : %s", path)
	}
	return nil
}
