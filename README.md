# article-bot

Bot Go qui lit des articles depuis un **CSV** ou une **base SQL** (PostgreSQL, MySQL, SQLite) et les publie sur n'importe quel site via son **API HTTP**. Exécution ponctuelle (CLI) : à lancer à la main, via cron ou en CI.

## Démarrage

```bash
go build -o article-bot .
cp config.example.yaml config.yaml   # adapter url, headers, body
export SITE_API_TOKEN=...            # secrets en variables d'env, jamais dans le yaml
./article-bot -dry-run               # affiche les requêtes sans rien envoyer
./article-bot                        # publie pour de vrai
```

Options : `-config fichier.yaml`, `-dry-run`, `-limit N`.

## Fonctionnement

1. Lit les lignes de la source (chaque colonne devient `{{.colonne}}` dans les templates).
2. Ignore celles déjà publiées (`published.json`) et celles dont `publish_at` est dans le futur.
3. Construit la requête à partir de `target.body` (template Go) et l'envoie.
4. Retry automatique sur erreur réseau / 429 / 5xx (backoff 1s, 2s, 4s).
5. Mémorise l'id distant renvoyé par le site ; en SQL, exécute `mark_published`.

Code de sortie ≠ 0 si au moins un article a échoué (pratique pour cron/CI).

## Fonctions de template

| Fonction | Exemple | Rôle |
|---|---|---|
| `json` | `{{json .title}}` | échappe une valeur en JSON |
| `split` | `{{json (split .tags ",")}}` | chaîne → liste |
| `trim` | `{{trim .title}}` | supprime les espaces |
| `default` | `{{default "draft" .status}}` | valeur par défaut |

Pour un site qui attend un formulaire plutôt que du JSON, mettre `Content-Type: application/x-www-form-urlencoded` et écrire le body en conséquence.

## Planifier

```cron
0 9 * * * cd /opt/article-bot && SITE_API_TOKEN=xxx ./article-bot >> bot.log 2>&1
```

## Tests

```bash
go test ./...
```

## Mode Vinted (compte perso)

Vinted n'a pas d'API publique, et ses CGU interdisent l'automatisation. Ce mode **prépare** donc les annonces sans jamais se connecter à Vinted. La mise en ligne reste manuelle, mais elle se résume à du copier-coller.

```bash
./article-bot vinted -csv annonces.csv -photos photos/ -out sortie/
```

CSV (`;` ou `,`, détecté automatiquement) — colonnes : `id;titre;description;prix;marque;taille;etat;categorie;couleur;matiere;photos` (photos séparées par `|`). Voir `exemple-vinted/`.

Sortie :
- `sortie/<id>-<titre>/` : photos renommées `01.jpg, 02.jpg…` + `annonce.txt`
- `sortie/index.html` : toutes les annonces avec boutons **Copier** et case **Publiée**. Les erreurs (prix, photo manquante…) s'affichent en rouge.

Suivi : `./article-bot vinted -done 1,2` marque des annonces publiées (fichier `vinted-publiees.json`).

### Suivi des ventes

Colonnes optionnelles du CSV : `prix_achat`, `date_mise_en_ligne`, `date_vente`, `prix_vendu` (dates `2026-12-31` ou `31/12/2026`). Une annonce avec `prix_vendu` ou `date_vente` renseigné compte comme vendue.

```bash
./article-bot vinted -csv annonces.csv -stats
```

Affiche : taux de vente, chiffre d'affaires, marge, remise moyenne vs prix affiché et délai moyen de vente. Deux tableaux : stats **par marque** et **par catégorie** (annonces, ventes, CA, marge, délai moyen), triés par nombre de ventes. C'est de quoi décider si le modèle tient avant de passer en Pro, et quoi racheter.

Export pour Excel : `./article-bot vinted -csv annonces.csv -stats -export stats/` écrit `stats-marques.csv` et `stats-categories.csv` (séparateur `;`, virgule décimale, ouverture directe dans Excel FR).

Passage en Vinted Pro : une fois l'accès à l'API Pro Integrations obtenu, le même CSV servira de source pour une publication automatique.
