#!/bin/sh
# Filo Linux per-user bootstrap. Safe with "curl ... | sh": all questions
# are read directly from the controlling terminal by the verified executable.
set -eu
umask 077
filo_language() {
    tag=${LC_ALL:-${LC_MESSAGES:-${LANG:-C}}}
    tag=$(printf '%s' "${tag%%[.@]*}" | LC_ALL=C tr 'A-Z_' 'a-z-')
    case "$tag-" in
        zh-hant-*|zh-tw-*|zh-mo-*|zh-hk-*|zh-cht-*) echo 2;; zh-*) echo 1;;
        ja-*) echo 3;; ko-*) echo 4;; de-*) echo 5;; es-*) echo 6;; fr-*) echo 7;;
        pl-*) echo 8;; pt-*) echo 9;; ru-*) echo 10;; vi-*) echo 11;; ar-*) echo 12;; *) echo 0;;
    esac
}
filo_text() {
    case "$1" in
# BEGIN generated installer messages
        unsupported) row='Unsupported platform|\0344\0270\0215\0346\0224\0257\0346\0214\0201\0346\0255\0244\0345\0271\0263\0345\0217\0260|\0344\0270\0215\0346\0224\0257\0346\0217\0264\0346\0255\0244\0345\0271\0263\0345\0217\0260|\0346\0234\0252\0345\0257\0276\0345\0277\0234\0343\0201\0256\0343\0203\0227\0343\0203\0251\0343\0203\0203\0343\0203\0210\0343\0203\0225\0343\0202\0251\0343\0203\0274\0343\0203\0240|\0354\0247\0200\0354\0233\0220\0355\0225\0230\0354\0247\0200 \0354\0225\0212\0353\0212\0224 \0355\0224\0214\0353\0236\0253\0355\0217\0274|Plattform nicht unterst\0303\0274tzt|Plataforma no compatible|Plateforme non prise en charge|Nieobs\0305\0202ugiwana platforma|Plataforma n\0303\0243o compat\0303\0255vel|\0320\0237\0320\0273\0320\0260\0321\0202\0321\0204\0320\0276\0321\0200\0320\0274\0320\0260 \0320\0275\0320\0265 \0320\0277\0320\0276\0320\0264\0320\0264\0320\0265\0321\0200\0320\0266\0320\0270\0320\0262\0320\0260\0320\0265\0321\0202\0321\0201\0321\0217|N\0341\0273\0201n t\0341\0272\0243ng kh\0303\0264ng \0304\0221\0306\0260\0341\0273\0243c h\0341\0273\0227 tr\0341\0273\0243|\0330\0247\0331\0204\0331\0205\0331\0206\0330\0265\0330\0251 \0330\0272\0331\0212\0330\0261 \0331\0205\0330\0257\0330\0271\0331\0210\0331\0205\0330\0251' ;;
        userOnly) row='Run as your normal user without sudo.|\0350\0257\0267\0347\0224\0250\0346\0231\0256\0351\0200\0232\0347\0224\0250\0346\0210\0267\0350\0277\0220\0350\0241\0214\0357\0274\0214\0344\0270\0215\0350\0246\0201\0344\0275\0277\0347\0224\0250 sudo\0343\0200\0202|\0350\0253\0213\0344\0273\0245\0344\0270\0200\0350\0210\0254\0344\0275\0277\0347\0224\0250\0350\0200\0205\0345\0237\0267\0350\0241\0214\0357\0274\0214\0345\0213\0277\0344\0275\0277\0347\0224\0250 sudo\0343\0200\0202|sudo \0343\0202\0222\0344\0275\0277\0343\0202\0217\0343\0201\0232\0344\0270\0200\0350\0210\0254\0343\0203\0246\0343\0203\0274\0343\0202\0266\0343\0203\0274\0343\0201\0247\0345\0256\0237\0350\0241\0214\0343\0201\0227\0343\0201\0246\0343\0201\0217\0343\0201\0240\0343\0201\0225\0343\0201\0204\0343\0200\0202|sudo \0354\0227\0206\0354\0235\0264 \0354\0235\0274\0353\0260\0230 \0354\0202\0254\0354\0232\0251\0354\0236\0220\0353\0241\0234 \0354\0213\0244\0355\0226\0211\0355\0225\0230\0354\0204\0270\0354\0232\0224.|Als normaler Benutzer ohne sudo ausf\0303\0274hren.|Ejecuta como usuario normal sin sudo.|Utilisez un compte ordinaire sans sudo.|Uruchom jako zwyk\0305\0202y u\0305\0274ytkownik bez sudo.|Execute como usu\0303\0241rio comum sem sudo.|\0320\0227\0320\0260\0320\0277\0321\0203\0321\0201\0321\0202\0320\0270\0321\0202\0320\0265 \0320\0276\0321\0202 \0320\0276\0320\0261\0321\0213\0321\0207\0320\0275\0320\0276\0320\0263\0320\0276 \0320\0277\0320\0276\0320\0273\0321\0214\0320\0267\0320\0276\0320\0262\0320\0260\0321\0202\0320\0265\0320\0273\0321\0217 \0320\0261\0320\0265\0320\0267 sudo.|Ch\0341\0272\0241y b\0341\0272\0261ng t\0303\0240i kho\0341\0272\0243n th\0306\0260\0341\0273\0235ng, kh\0303\0264ng d\0303\0271ng sudo.|\0330\0264\0330\0272\0331\0221\0331\0204 \0330\0250\0330\0255\0330\0263\0330\0247\0330\0250\0331\0203 \0330\0247\0331\0204\0330\0271\0330\0247\0330\0257\0331\0212 \0330\0257\0331\0210\0331\0206 sudo.' ;;
        invalid) row='Invalid option or value|\0345\0217\0202\0346\0225\0260\0346\0210\0226\0345\0200\0274\0346\0227\0240\0346\0225\0210|\0351\0201\0270\0351\0240\0205\0346\0210\0226\0345\0200\0274\0347\0204\0241\0346\0225\0210|\0343\0202\0252\0343\0203\0227\0343\0202\0267\0343\0203\0247\0343\0203\0263\0343\0201\0276\0343\0201\0237\0343\0201\0257\0345\0200\0244\0343\0201\0214\0347\0204\0241\0345\0212\0271\0343\0201\0247\0343\0201\0231|\0354\0236\0230\0353\0252\0273\0353\0220\0234 \0354\0230\0265\0354\0205\0230 \0353\0230\0220\0353\0212\0224 \0352\0260\0222|Ung\0303\0274ltige Option oder Angabe|Opci\0303\0263n o valor no v\0303\0241lido|Option ou valeur incorrecte|Nieprawid\0305\0202owa opcja lub warto\0305\0233\0304\0207|Op\0303\0247\0303\0243o ou valor inv\0303\0241lido|\0320\0235\0320\0265\0320\0262\0320\0265\0321\0200\0320\0275\0321\0213\0320\0271 \0320\0277\0320\0260\0321\0200\0320\0260\0320\0274\0320\0265\0321\0202\0321\0200 \0320\0270\0320\0273\0320\0270 \0320\0267\0320\0275\0320\0260\0321\0207\0320\0265\0320\0275\0320\0270\0320\0265|T\0303\0271y ch\0341\0273\0215n ho\0341\0272\0267c gi\0303\0241 tr\0341\0273\0213 kh\0303\0264ng h\0341\0273\0243p l\0341\0273\0207|\0330\0256\0331\0212\0330\0247\0330\0261 \0330\0243\0331\0210 \0331\0202\0331\0212\0331\0205\0330\0251 \0330\0272\0331\0212\0330\0261 \0330\0265\0330\0247\0331\0204\0330\0255\0330\0251' ;;
        fetchFailed) row='Could not download the release|\0346\0227\0240\0346\0263\0225\0344\0270\0213\0350\0275\0275\0345\0217\0221\0350\0241\0214\0345\0214\0205|\0347\0204\0241\0346\0263\0225\0344\0270\0213\0350\0274\0211\0347\0231\0274\0350\0241\0214\0347\0211\0210|\0343\0203\0252\0343\0203\0252\0343\0203\0274\0343\0202\0271\0343\0202\0222\0343\0203\0200\0343\0202\0246\0343\0203\0263\0343\0203\0255\0343\0203\0274\0343\0203\0211\0343\0201\0247\0343\0201\0215\0343\0201\0276\0343\0201\0233\0343\0202\0223|\0353\0246\0264\0353\0246\0254\0354\0212\0244\0353\0245\0274 \0353\0213\0244\0354\0232\0264\0353\0241\0234\0353\0223\0234\0355\0225\0240 \0354\0210\0230 \0354\0227\0206\0354\0212\0265\0353\0213\0210\0353\0213\0244|Download der Version fehlgeschlagen|No se pudo descargar la versi\0303\0263n|T\0303\0251l\0303\0251chargement de la version impossible|Nie mo\0305\0274na pobra\0304\0207 wydania|N\0303\0243o foi poss\0303\0255vel baixar a vers\0303\0243o|\0320\0235\0320\0265 \0321\0203\0320\0264\0320\0260\0320\0273\0320\0276\0321\0201\0321\0214 \0321\0201\0320\0272\0320\0260\0321\0207\0320\0260\0321\0202\0321\0214 \0320\0262\0321\0213\0320\0277\0321\0203\0321\0201\0320\0272|Kh\0303\0264ng t\0341\0272\0243i \0304\0221\0306\0260\0341\0273\0243c b\0341\0272\0243n ph\0303\0241t h\0303\0240nh|\0330\0252\0330\0271\0330\0260\0331\0221\0330\0261 \0330\0252\0331\0206\0330\0262\0331\0212\0331\0204 \0330\0247\0331\0204\0330\0245\0330\0265\0330\0257\0330\0247\0330\0261' ;;
        checksum) row='Checksum mismatch|\0346\0240\0241\0351\0252\0214\0345\0222\0214\0344\0270\0215\0345\0214\0271\0351\0205\0215|\0346\0240\0241\0351\0251\0227\0347\0242\0274\0344\0270\0215\0347\0254\0246|\0343\0203\0201\0343\0202\0247\0343\0203\0203\0343\0202\0257\0343\0202\0265\0343\0203\0240\0343\0201\0214\0344\0270\0200\0350\0207\0264\0343\0201\0227\0343\0201\0276\0343\0201\0233\0343\0202\0223|\0354\0262\0264\0355\0201\0254\0354\0204\0254 \0353\0266\0210\0354\0235\0274\0354\0271\0230|Pr\0303\0274fsumme stimmt nicht \0303\0274berein|La suma de verificaci\0303\0263n no coincide|Somme de contr\0303\0264le incorrecte|Niezgodna suma kontrolna|Soma de verifica\0303\0247\0303\0243o incorreta|\0320\0232\0320\0276\0320\0275\0321\0202\0321\0200\0320\0276\0320\0273\0321\0214\0320\0275\0320\0260\0321\0217 \0321\0201\0321\0203\0320\0274\0320\0274\0320\0260 \0320\0275\0320\0265 \0321\0201\0320\0276\0320\0262\0320\0277\0320\0260\0320\0264\0320\0260\0320\0265\0321\0202|M\0303\0243 ki\0341\0273\0203m tra kh\0303\0264ng kh\0341\0273\0233p|\0330\0247\0331\0204\0331\0205\0330\0254\0331\0205\0331\0210\0330\0271 \0330\0247\0331\0204\0330\0247\0330\0256\0330\0252\0330\0250\0330\0247\0330\0261\0331\0212 \0330\0272\0331\0212\0330\0261 \0331\0205\0330\0252\0330\0267\0330\0247\0330\0250\0331\0202' ;;
        failed) row='Installation failed|\0345\0256\0211\0350\0243\0205\0345\0244\0261\0350\0264\0245|\0345\0256\0211\0350\0243\0235\0345\0244\0261\0346\0225\0227|\0343\0202\0244\0343\0203\0263\0343\0202\0271\0343\0203\0210\0343\0203\0274\0343\0203\0253\0345\0244\0261\0346\0225\0227|\0354\0204\0244\0354\0271\0230 \0354\0213\0244\0355\0214\0250|Installation fehlgeschlagen|Error de instalaci\0303\0263n|\0303\0211chec de l\0342\0200\0231installation|B\0305\0202\0304\0205d instalacji|Falha na instala\0303\0247\0303\0243o|\0320\0236\0321\0210\0320\0270\0320\0261\0320\0272\0320\0260 \0321\0203\0321\0201\0321\0202\0320\0260\0320\0275\0320\0276\0320\0262\0320\0272\0320\0270|C\0303\0240i \0304\0221\0341\0272\0267t th\0341\0272\0245t b\0341\0272\0241i|\0331\0201\0330\0264\0331\0204 \0330\0247\0331\0204\0330\0252\0330\0253\0330\0250\0331\0212\0330\0252' ;;
# END generated installer messages
        *) printf '%s' "$1"; return;;
    esac
    n=$(filo_language)
    while [ "$n" -gt 0 ]; do row=${row#*|}; n=$((n-1)); done
    printf '%b' "${row%%|*}"
}
die() {
    case "$*" in
        'Run setup'*) id=userOnly;; *'requires Linux'*|*'Supported processors'*) id=unsupported;;
        *checksum*|*Checksum*) id=checksum;; *'release directory'*|Invalid*|Missing*|Specify*) id=invalid;;
        *'release'*|*fetch*|*curl*) id=fetchFailed;; *) id=failed;;
    esac
    if [ "$(filo_language)" != 0 ]; then printf 'Filo: %s\n' "$(filo_text "$id")" >&2; fi
    printf 'Filo: %s\n' "$*" >&2; exit 1
}

main() {
    [ "$(uname -s)" = Linux ] || die "This installer requires Linux."
    [ "$(id -u)" != 0 ] || die "Run setup from your normal user account without sudo."
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) die "Supported processors are x86-64 and ARM64." ;;
    esac
    asset=filo-linux-$arch
    # Extract the bootstrap flag before considering any network request.
    # Rotate untouched arguments once, preserving quoting and their order.
    src=
    remaining=$#
    while [ "$remaining" -gt 0 ]; do
        opt=$1
        shift
        remaining=$((remaining - 1))
        case "$opt" in
            --offline)
                [ "$remaining" -gt 0 ] || die "Missing release directory."
                folder=$1
                shift
                remaining=$((remaining - 1)) ;;
            --offline=*) folder=${opt#--offline=} ;;
            *) set -- "$@" "$opt"; continue ;;
        esac
        [ -z "$src" ] || die "Specify only one offline release."
        case "$folder" in ''|--*) die "Missing release directory." ;; esac
        src=$(CDPATH='' cd -- "$folder" && pwd -P) || die "Invalid release directory."
    done
    action=install
    case "${1-}" in
        install|upgrade|status|uninstall|list-clients|start|stop|restart|pair|identity) action=$1; shift ;;
    esac
    case "${HOME-}" in /*) ;; *) die "No absolute home directory." ;; esac
    work=$(mktemp -d "$HOME/.filo-setup.XXXXXXXXXX")
    trap 'rm -f -- "$work/$asset" "$work/checksums-linux.txt"; rmdir -- "$work"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM HUP
    if [ -z "$src" ]; then
        command -v curl >/dev/null || die "curl is required for online installation."
        repo=https://github.com/newo-ether/filo/releases
        version=${FILO_VERSION-}
        if [ -z "$version" ]; then
            target=$(curl -q -fsS --proto '=https' --retry 2 --connect-timeout 12 --max-time 30 \
                -o /dev/null -w '%{redirect_url}' "$repo/latest")
            case "$target" in "$repo"/tag/*) version=${target##*/} ;; *) die "No published Filo version found." ;; esac
        fi
        case "$version" in *[!0-9.v]*) die "Invalid Filo version." ;; esac
        printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || die "Invalid Filo version."
        for name in checksums-linux.txt "$asset"; do
            max=65536
            [ "$name" != "$asset" ] || max=134217728
            url="$repo/download/$version/$name"
            # Follow each asset redirect explicitly. Never forward credentials
            # or let a release location choose an arbitrary host or protocol.
            i=0
            while :; do
                i=$((i+1))
                [ "$i" -le 6 ] || die "Too many release redirects."
                case "$url" in
                    https://github.com/*|https://release-assets.githubusercontent.com/*|https://objects.githubusercontent.com/*) ;;
                    *) die "Unexpected release location." ;;
                esac
                location=$(curl -q -fsS --retry 2 --proto '=https' --connect-timeout 12 --max-time 240 \
                    --max-filesize "$max" -o "$work/$name" -w '%{http_code} %{redirect_url}' "$url") ||
                    die "Could not fetch $name for $version. The current installation was left untouched."
                case "$location" in
                    '200 '*) break ;;
                    30[12378]' '*) url=${location#* } ;;
                    *) die "Unexpected release response." ;;
                esac
            done
        done
    else
        for name in checksums-linux.txt "$asset"; do
            [ -f "$src/$name" ] && [ ! -L "$src/$name" ] || die "Missing release file $name."
            cp -- "$src/$name" "$work/$name"
        done
    fi
    cd -- "$work"
    [ "$(wc -c < checksums-linux.txt)" -le 65536 ] && [ "$(wc -c < "$asset")" -le 134217728 ] ||
        die "Release asset exceeds size limit."
    hash=$(awk -v file="$asset" '$2==file || $2=="*"file { n++; if(NF!=2 || length($1)!=64 || $1~/[^a-f0-9A-F]/) bad=1; h=$1 }
        END {if (bad || n!=1) exit 1; print tolower(h)}' checksums-linux.txt) || die "Missing or ambiguous Linux checksum."
    printf '%s  %s\n' "$hash" "$asset" | sha256sum --check --status - || die "Linux binary checksum mismatch."
    chmod 700 "$asset"
    "./$asset" "$action" "$@"
}
main "$@"
