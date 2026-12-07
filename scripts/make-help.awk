# `make help` et `make help-check` (ADR-0182), sur les fichiers de $(MAKEFILE_LIST).
#
# Une cible se documente sur sa propre ligne : `cible: dépendances ## description`.
#   mode=list  : la liste des cibles et de leur description, dans l'ordre des fichiers ;
#   mode=check : échoue si une cible n'a pas de description, si une cible n'est pas déclarée
#                .PHONY, ou si un nom de .PHONY n'est défini nulle part. L'aide reste ainsi
#                exhaustive : une cible ajoutée sans « ## » fait échouer la CI (job Changes).

# Une ligne de règle : un nom, « : », et ni « = » (affectation `X:=`) ni « : » (règle double).
function rule_name(line,    name) {
  if (line !~ /^[A-Za-z0-9_-]+:([^=:]|$)/) return ""
  name = line
  sub(/:.*/, "", name)
  return name
}

/^\.PHONY:/ {
  for (i = 2; i <= NF; i++) phony[$i] = FILENAME
  next
}

{
  name = rule_name($0)
  if (name == "") next
  desc = ""
  if (index($0, "## ") > 0) {
    desc = substr($0, index($0, "## ") + 3)
  }
  if (!(name in where)) order[++count] = name
  where[name] = FILENAME ":" FNR
  if (desc != "") help[name] = desc
}

END {
  bad = 0
  if (mode == "check") {
    for (i = 1; i <= count; i++) {
      name = order[i]
      if (!(name in help)) { printf "%s : la cible « %s » n'a pas de description « ## » (make help)\n", where[name], name; bad = 1 }
      if (!(name in phony)) { printf "%s : la cible « %s » n'est pas déclarée .PHONY\n", where[name], name; bad = 1 }
    }
    for (name in phony) {
      if (!(name in where)) { printf "%s : « %s » est déclarée .PHONY mais n'est définie nulle part\n", phony[name], name; bad = 1 }
    }
    if (!bad) printf "make help : %d cibles, toutes décrites et déclarées .PHONY\n", count
    exit bad
  }
  for (i = 1; i <= count; i++) {
    name = order[i]
    printf "  %-24s %s\n", name, help[name]
  }
}
