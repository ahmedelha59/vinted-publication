package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const csvTest = `id;titre;description;prix;marque;taille;etat;categorie;couleur;matiere;photos;prix_achat;date_mise_en_ligne;date_vente;prix_vendu
1;Pull rouge;d;18,00;Zara;M;;Pulls;;;a.jpg;5;2026-12-01;2026-12-06;16
2;Jean bleu;d;15;Levi's;W28;;Jeans;;;a.jpg;4;2026-12-02;;
3;Pull gris;d;20;Zara;M;;Pulls;;;a.jpg;6;03/12/2026;12/12/2026;17,5
4;Jean noir;d;22;Levi's;W30;;Jeans;;;a.jpg;7;2026-12-04;2026-12-05;20
5;Sans marque;d;10;;;;;;;a.jpg;;;;
`

func chargerTest(t *testing.T) []Annonce {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.csv")
	if err := os.WriteFile(p, []byte(csvTest), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := lireAnnonces(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 5 {
		t.Fatalf("attendu 5 annonces, obtenu %d", len(a))
	}
	return a
}

func presque(a, b float64) bool { return math.Abs(a-b) < 0.001 }

func TestLectureCSV(t *testing.T) {
	a := chargerTest(t)
	if a[0].Prix != 18 || a[0].PrixVendu != 16 || a[0].PrixAchat != 5 {
		t.Errorf("prix mal lus: %+v", a[0])
	}
	if a[2].PrixVendu != 17.5 { // virgule décimale
		t.Errorf("prix_vendu 17,5 lu comme %v", a[2].PrixVendu)
	}
	if a[1].DateVente != "" || a[1].PrixVendu != 0 {
		t.Errorf("annonce 2 ne devrait pas être vendue: %+v", a[1])
	}
}

func TestStatsParMarque(t *testing.T) {
	g := calculerGroupes(chargerTest(t), func(a Annonce) string { return a.Marque })
	if len(g) != 3 {
		t.Fatalf("attendu 3 groupes, obtenu %d: %+v", len(g), g)
	}
	// tri : Zara (2 ventes), Levi's (1), (non renseigné) (0)
	if g[0].Nom != "Zara" || g[1].Nom != "Levi's" || g[2].Nom != "(non renseigné)" {
		t.Fatalf("ordre inattendu: %v %v %v", g[0].Nom, g[1].Nom, g[2].Nom)
	}
	z := g[0]
	if z.Total != 2 || z.Vendues != 2 || !presque(z.CA, 33.5) || !presque(z.Marge, 22.5) {
		t.Errorf("Zara: %+v", z)
	}
	// délais : 5 jours (ISO) et 9 jours (format JJ/MM/AAAA) -> 7 en moyenne
	if d, ok := z.delai(); !ok || !presque(d, 7) {
		t.Errorf("délai Zara = %v (ok=%v), attendu 7", d, ok)
	}
	l := g[1]
	if l.Total != 2 || l.Vendues != 1 || !presque(l.CA, 20) || !presque(l.Marge, 13) {
		t.Errorf("Levi's: %+v", l)
	}
	if _, ok := g[2].delai(); ok {
		t.Error("groupe sans vente ne doit pas avoir de délai")
	}
}

func TestExportStats(t *testing.T) {
	a := chargerTest(t)
	dir := filepath.Join(t.TempDir(), "sortie") // dossier à créer
	m := calculerGroupes(a, func(a Annonce) string { return a.Marque })
	c := calculerGroupes(a, func(a Annonce) string { return a.Categorie })
	if err := exporterStats(dir, m, c); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "stats-marques.csv"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.HasPrefix(s, "\ufeff") {
		t.Error("BOM UTF-8 manquant (Excel afficherait mal les accents)")
	}
	for _, want := range []string{
		"marque;annonces;vendues;taux_vente_pct;ca;marge;delai_moyen_jours",
		"Zara;2;2;100;33,50;22,50;7,0",
		"Levi's;2;1;50;20,00;13,00;1,0",
		"(non renseigné);1;0;0;0,00;0,00;",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("ligne absente %q dans:\n%s", want, s)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "stats-categories.csv")); err != nil {
		t.Error("stats-categories.csv non créé")
	}
}

func TestParseDate(t *testing.T) {
	for _, v := range []string{"2026-12-31", "31/12/2026"} {
		if _, ok := parseDate(v); !ok {
			t.Errorf("date %q non reconnue", v)
		}
	}
	if _, ok := parseDate("pas une date"); ok {
		t.Error("date invalide acceptée")
	}
}
