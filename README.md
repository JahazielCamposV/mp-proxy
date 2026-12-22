# mapproxy

Proxy HTTP/HTTPS local para depurar: intercepta solo los sitios del filtro, muestra las peticiones en un
inspector web en vivo (con soporte de GraphQL) y redirige rutas con reglas de mapeo.

## Guía rápida: hazlo funcionar en tu máquina

### 1. Requisitos
- [Go](https://go.dev/dl/) 1.22 o superior (`go version` para comprobarlo).
- Google Chrome (en Linux también sirve Chromium).

Funciona en macOS, Windows y Linux. No tiene más dependencias.

### 2. Consigue el binario
Con el repositorio (incluye la demo de `example/`):

    git clone https://github.com/JahazielCamposV/mp-proxy.git
    cd mp-proxy
    go build -o mapproxy ./cmd/mapproxy

O sin clonar:

    go install github.com/JahazielCamposV/mp-proxy/cmd/mapproxy@latest

`go install` deja el binario en `~/go/bin`. Si la terminal responde `command not found`, agrega esa carpeta al `PATH` o usa la ruta completa (`~/go/bin/mapproxy`). En ese caso escribe `mapproxy` donde esta guía dice `./mapproxy`. En Windows el binario es `mapproxy.exe`.

### 3. Arráncalo

    ./mapproxy -chrome -open https://www.example.com/

La primera vez se crean solos, en la carpeta desde donde lo ejecutas:
- `rules.json`, interceptando todos los sitios;
- `mapproxy-ca.crt` y `mapproxy-ca.key`, la CA propia de tu máquina.

Arráncalo siempre desde la misma carpeta: ahí busca la configuración y la CA.

`-chrome` abre un Chrome aislado que ya usa el proxy y confía solo en la CA de mapproxy, con dos pestañas:
el sitio y el inspector (http://127.0.0.1:8889). No se instala nada en el sistema, y tu Chrome normal no se toca.
Ese Chrome muestra un aviso amarillo sobre el flag `--ignore-certificate-errors-spki-list`: es lo esperado y se puede cerrar.

### 4. Comprueba que intercepta
Navega en la pestaña del sitio: cada petición aparece en vivo en el inspector, con su status, tiempos, headers y bodies.

### 5. Manda una ruta a tu localhost
1. En el inspector, haz clic en una petición y luego en **Mapear…**.
2. Elige el alcance (todo el sitio, esa carpeta o solo esa ruta) y escribe el destino, por ejemplo `http://localhost:3000/*`.
3. Presiona **Guardar y aplicar** y recarga el sitio.

Sabes que el mapeo se está aplicando porque:
- la petición lleva la etiqueta **mapeada** en la lista;
- su detalle muestra **Original** y **Destino**;
- la terminal la registra con `⇒` seguido del destino.

### 6. Prueba la demo incluida (opcional)
Con el repositorio clonado, en dos terminales:

    python3 -m http.server 3000 -d example
    ./mapproxy -config rules.example.json -chrome -open https://www.example.com/

La página de `https://www.example.com/` mostrará el contenido local de `example/`.

### 7. Detenlo
`Ctrl+C` en la terminal. Cierra también el Chrome aislado.

### Si algo no funciona
- **No abre Chrome**: la terminal dice que no lo encontró y muestra los flags para abrirlo a mano.
- **`address already in use`**: otro programa usa el puerto 8888 u 8889. Cambia los puertos con `-addr 127.0.0.1:9000 -ui 127.0.0.1:9001`.
- **Un sitio falla al interceptarlo**: en el detalle de una de sus peticiones usa "Dejar de interceptar este host"; pasará sin descifrar.
- **Guardaste una regla y no cambia nada**: las reglas solo afectan a peticiones nuevas; recarga el sitio. Revisa también que la regla esté activa y pruébala con **Probar** en "Sitios y reglas".
- **El sitio usa certificados autofirmados (QA o dev)**: agrega `-insecure-upstream`.
- **Estás detrás de un proxy corporativo**: ver "Red corporativa".
- **El emulador de Android se quedó sin red**: le quedó puesto el proxy; quítalo con `adb shell settings put global http_proxy :0` (con varios dispositivos conectados, `adb -s <serial> shell ...`).

## Emulador de Android
Con el emulador ya encendido:

    ./mapproxy -android

mapproxy busca `adb` (en el `PATH`, en `ANDROID_HOME` o `ANDROID_SDK_ROOT`, o en la carpeta por defecto del SDK), copia `mapproxy-ca.crt` a la carpeta de Descargas del emulador, le pone el proxy en `10.0.2.2` (así ve el emulador a tu máquina) y abre los ajustes de seguridad. Si el emulador acaba de arrancar y su almacenamiento aún no está listo, espera unos segundos y reintenta. Al salir con `Ctrl+C`, o al cerrar la terminal, le quita el proxy.
Solo puede haber un dispositivo conectado; si hay varios, elige uno con `ANDROID_SERIAL=emulator-5554 ./mapproxy -android`.
Solo funciona con el emulador: mapproxy rechaza un dispositivo físico, porque ahí `10.0.2.2` no es tu máquina y se quedaría sin red.

Lo que falta se hace a mano, una vez por CA:

1. En el emulador abre, según la versión de Android (los nombres cambian un poco):
   - Android 14: Seguridad y privacidad → Más seguridad y privacidad → Cifrado y credenciales → Instalar un certificado → Certificado de CA.
   - Versiones anteriores: Ajustes → Seguridad → Cifrado y credenciales → Instalar un certificado → Certificado de CA.
2. Acepta el aviso y elige `mapproxy-ca.crt` en Descargas.
3. Haz que el build de debug de tu app confíe en las CA de usuario. En `res/xml/network_security_config.xml`:

       <?xml version="1.0" encoding="utf-8"?>
       <network-security-config>
           <debug-overrides>
               <trust-anchors>
                   <certificates src="user" />
               </trust-anchors>
           </debug-overrides>
       </network-security-config>

   Y en la etiqueta `<application>` del `AndroidManifest.xml`:

       android:networkSecurityConfig="@xml/network_security_config"

   Si tu app ya tiene ese archivo, agrégale solo el bloque `debug-overrides`.

### Lo que hay que saber
- Limita la intercepción a los sitios de tu app: en "Sitios y reglas" apaga "Interceptar todos los sitios" y agrega tus dominios. Las apps del sistema y los servicios de Google no confían en las CA de usuario y fallan mientras todo se intercepta (verás `tls: unknown certificate` en el log). Hazlo antes de instalar la CA, porque cambiar los sitios la reemite.
- Las llamadas de tu app a `http://10.0.2.2:<puerto>` llegan a esta máquina y aparecen en el inspector con esa misma URL. La lista de sitios no acepta IPs: en modo lista las llamadas por HTTP se ven completas pero las reglas de mapeo no les aplican, y las de HTTPS pasan sin descifrar (🔒).
- Las reglas de mapeo funcionan igual: el destino (por ejemplo `http://localhost:3000`) lo resuelve mapproxy en tu máquina, no el emulador.
- El certificate pinning debe estar apagado en debug.
- Flutter no usa el proxy del sistema.
- En modo lista la CA se reemite cuando cambian los sitios: hay que volver a copiarla (ejecuta otra vez `mapproxy -android`) e instalarla en el emulador.
- En modo "todos los sitios" la CA puede firmar cualquier dominio: instálala solo en un emulador de desarrollo.
- Los builds de release y las apps de terceros quedan fuera: no confían en las CA de usuario.
- Si mapproxy se cierra de golpe (por ejemplo con `kill -9`), el emulador se queda con el proxy y sin red. Quítalo con `adb shell settings put global http_proxy :0`; si hay varios dispositivos conectados necesita `-s <serial>` (`adb devices` los lista y mapproxy imprime el comando exacto al conectar).

## Inspector
- El indicador junto a "Sitios y reglas" dice siempre qué se intercepta (todos los sitios, N sitios o nada) y abre ese diálogo al hacer clic; "En vivo" arriba a la derecha indica que el inspector está conectado al proxy.
- Por defecto se **interceptan todos los sitios**: todo aparece completo.
- **Selector de hosts**: buscas (ej. "example"), marcas uno o varios, o presionas Enter para seleccionar todas las
  coincidencias. Los hosts están ordenados por cantidad de peticiones, y la selección se recuerda.
  "Filtrar por este host" en el detalle filtra directo.
- **Excluidos** (en Sitios y reglas, o con "Dejar de interceptar este host" en el detalle, que se puede deshacer): pasan sin descifrar y aparecen como 🔒.
  Útil si algún sitio falla al interceptarlo.
- Con "Interceptar todos los sitios" desactivado, solo se descifra la lista de sitios.
- Los WebSockets funcionan a través del proxy (status 101) y se pueden filtrar.
- La lista muestra las peticiones en vivo, con una cascada de tiempos. Las pendientes aparecen rayadas.
- Búsqueda (tecla `/`): revisa URL, headers, bodies de request y response, y nombres de operaciones GraphQL.
- Filtros: Solo GraphQL, host, status (incluido "GraphQL con errors") y tipo.
- Detalle: pestaña GraphQL (operación, query, variables, errors y data), Request, Response y Headers.
- Copiar cURL, Exportar HAR (de lo visible, se abre en el Network de DevTools) y Limpiar (pide una segunda confirmación con un clic).
- Con ↑ y ↓ navegas entre peticiones.

GraphQL se detecta en POST JSON (una operación o un lote), en GET con `?query=` y en persisted queries (APQ).
Para ver los bodies, el proxy pide gzip al servidor y lo descomprime.
Todo vive en memoria: 5000 peticiones y 5 MB por body (ajusta con `-max` y `-body-mb`).

## Route mapping desde el inspector
- **Reglas** (arriba a la derecha): agrega, edita, activa o desactiva, reordena y borra reglas.
- **Mapear…** en el detalle de una petición: eliges el alcance (**Todo el sitio**, que es el default, **Esta carpeta** o **Solo esta ruta**) y escribes el destino.
- **Probar**: pegas una URL y ves qué regla aplica y a dónde iría, antes de guardar.
- **Guardar y aplicar**: entra en efecto al instante, sin reiniciar, y se guarda en el archivo de config.
- **Sitios**: agrega o quita dominios en caliente (`qa.sitio.com`, `*.sitio.com` o pegando una URL). La CA se reemite con la misma llave, así que el Chrome aislado la sigue aceptando. Si un sitio ya estaba abierto, recarga la pestaña.

## Editar y reenviar
- **Editar y reenviar** en el detalle, o **Nueva petición** arriba: editas método, URL, headers y body.
  Para GraphQL, editas operationName, query y variables por separado. Para enviar: ⌘↵.
- La respuesta aparece como fila nueva, marcada "reenviada de #N". Lleva tus cookies y tokens: úsalo en QA o dev.
- "Aplicar reglas de mapeo" decide si el reenvío pasa por las reglas.

## Red corporativa
- `-upstream-proxy http://proxy.empresa.com:8080`: sale por el proxy corporativo (acepta usuario:contraseña en la URL).
  Localhost e IPs privadas salen directo. `-upstream-bypass intranet.example,qa.example.com` agrega dominios que también salen directo.
- `-insecure-upstream`: acepta certificados autofirmados o inválidos de los servidores interceptados (QA o dev).
  En Mac, la CA corporativa instalada en el llavero ya se respeta sin este flag.

## Flags
- `-addr`    proxy (default `127.0.0.1:8888`)
- `-ui`      inspector (default `127.0.0.1:8889`)
- `-config`  archivo de reglas (default `rules.json`)
- `-chrome`  abre el Chrome aislado
- `-android` conecta el emulador de Android (ver "Emulador de Android"). Requiere que `-addr` escuche en `127.0.0.1`, `localhost` o `0.0.0.0`
- `-open`    URL a abrir en ese Chrome
- `-max`     peticiones que se guardan en memoria (default `5000`, mínimo 1)
- `-body-mb` MB máximos que se guardan por body (default `5`, 0 no guarda bodies). Un body más grande se reenvía completo, pero el inspector solo guarda el inicio.
- `-upstream-proxy`, `-upstream-bypass`, `-insecure-upstream`: ver "Red corporativa". `-upstream-proxy` solo acepta `http://`.

## rules.json
- `all`: `true` intercepta todos los sitios (salvo `exclude`). Si el archivo no trae `all`, se intercepta todo solo cuando `filter` está vacío; con un `filter` con hosts, solo se interceptan esos. Un `"*"` en `filter` equivale a `all: true`.
  Ejemplo: `{"filter":["example.com","*.example.com"],"rules":[]}` intercepta solo example.com; el resto pasa como túnel.
- `filter`: los hosts que se interceptan cuando `all` es `false` (se admite `*.dominio.com`).
- `exclude`: hosts que nunca se descifran, aunque `all` sea `true` o estén en `filter`. Las exclusiones ganan.
- Lo que no se intercepta (fuera del filtro o excluido) pasa como túnel HTTPS: no se descifra, pero sí aparece en el inspector como 🔒, con host, bytes y duración.
- `rules`: reglas de mapeo, `from` → `to`. Un `*` al final copia el resto del path y del query string. Ejemplo:
      { "from": "https://www.example.com/api/*", "to": "http://localhost:8080/api/*" }

## La CA
Los archivos de la CA se crean en el directorio desde el que ejecutas mapproxy: arráncalo siempre desde el mismo directorio para reutilizar la CA.
La primera vez se generan `mapproxy-ca.crt` y `mapproxy-ca.key`. En modo "todos los sitios" la CA puede firmar
cualquier dominio, pero solo el Chrome aislado confía en ella: no la instales en el sistema en ese modo (para el emulador, ver "Emulador de Android").
En modo lista, la CA lleva Name Constraints y solo puede firmar para esos dominios.
No subas `mapproxy-ca.key` a Git. El HAR exportado incluye cookies y tokens: trátalo como secreto.

## Limitaciones
Los WebSockets seguros (`wss://`) funcionan en hosts interceptados. No se soporta `ws://` (sin TLS) por la ruta del proxy HTTP: se quita la cabecera `Upgrade`, así que el handshake no se completa.
Hacia el navegador usa HTTP/1.1 (hacia el servidor, HTTP/2).

## Estructura
- `cmd/mapproxy`: flags, validación y arranque.
- `internal/config`: configuración (`rules.json`), reglas de mapeo, sitios y su validación.
- `internal/ca`: la CA local, sus Name Constraints y los certificados por host.
- `internal/graphql`: detección de operaciones GraphQL y de `errors` en la respuesta.
- `internal/capture`: peticiones capturadas, el almacén en memoria con suscriptores y el export a HAR.
- `internal/proxy`: el proxy (HTTP, CONNECT, túneles, WebSockets), la config en vivo y el reenvío con captura.
- `internal/inspector`: la API HTTP del inspector y la interfaz web (`web/`: `index.html`, `app.js`, `style.css`).
- `internal/browser`: el Chrome aislado y el hash SPKI de la CA.
- `internal/android`: el proxy y la CA en el emulador de Android, por `adb`.

## Licencia
MIT. Consulta el archivo [LICENSE](LICENSE).
