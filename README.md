# OpenCHAMI Magellan

[![Build](https://github.com/OpenCHAMI/magellan/actions/workflows/build.yml/badge.svg)](https://github.com/OpenCHAMI/magellan/actions/workflows/build.yml)
[![Lint](https://github.com/OpenCHAMI/magellan/actions/workflows/lint.yml/badge.svg)](https://github.com/OpenCHAMI/magellan/actions/workflows/lint.yml)
[![REUSE compliance](https://github.com/OpenCHAMI/magellan/actions/workflows/reuse.yaml/badge.svg)](https://github.com/OpenCHAMI/magellan/actions/workflows/reuse.yaml)
[![Test](https://github.com/OpenCHAMI/magellan/actions/workflows/test.yml/badge.svg)](https://github.com/OpenCHAMI/magellan/actions/workflows/test.yml)

The `magellan` CLI tool is a Redfish-based, board management controller (BMC) discovery tool designed to scan networks and is written in Go. The tool collects information from BMC nodes using the provided Redfish RESTful API with [`gofish`](https://github.com/stmcginnis/gofish) and loads the queried data into an [SMD](https://github.com/OpenCHAMI/smd/) instance. The tool strives to be more flexible by implementing multiple methods of discovery to work for a wider range of systems (WIP) and is capable of being used independently of other tools or services.

> [!NOTE]
> The v0.1.0 version of `magellan` is incompatible with `smd` v2.15.3 and earlier due to `smd` lacking the inventory parsing code used with `magellan`'s output.**

<!-- TOC start (generated with https://github.com/derlin/bitdowntoc) -->

- [OpenCHAMI Magellan](#openchami-magellan)
	- [Main Features](#main-features)
	- [Getting Started](#getting-started)
	- [Documentation](#documentation)
	- [Building the Executable](#building-the-executable)
		- [Building on Debian 12 (Bookworm)](#building-on-debian-12-bookworm)
		- [Docker](#docker)
		- [Arch Linux (AUR)](#arch-linux-aur)
	- [Local checks before pushing](#local-checks-before-pushing)
	- [Usage](#usage)
		- [Checking for Redfish](#checking-for-redfish)
		- [BMC ID Mapping](#bmc-id-mapping)
		- [Running the Tool](#running-the-tool)
			- [Modular Workflows](#modular-workflows)
		- [PDU Inventory Collection](#pdu-inventory-collection)
		- [Starting the Emulator](#starting-the-emulator)
		- [Updating Firmware](#updating-firmware)
		- [Managing Power](#managing-power)
		- [Configuring BMC Settings](#configuring-bmc-settings)
		- [Daemon Mode](#daemon-mode)
		- [Getting an Access Token](#getting-an-access-token)
		- [Running with Docker](#running-with-docker)
		- [Environment Variables](#environment-variables)
	- [How It Works](#how-it-works)
	- [TODO](#todo)
	- [Copyright](#copyright)

<!-- TOC end -->

<!-- TOC --><a name="openchami-magellan"></a>

## Main Features

The `magellan` tool comes packed with a handleful of features for doing discovery, such as:

- Simple network scanning
- Redfish-based inventory collection
- Redfish-based firmware updating
- Redfish-based power control
- Redfish-based BMC configuration
- Integration with OpenCHAMI SMD
- Write inventory data to JSON
- Store and manage BMC secrets

See the [TODO](#todo) section for a list of soon-ish goals planned.

## Getting Started

[Build](#building-the-executable) and [run on bare metal](#running-the-tool) or run and test with Docker using the [latest prebuilt image](#running-with-docker). For quick testing, the repository integrates a Redfish emulator that can be run by executing the `emulator/setup.sh` script or running `make emulator`.

## Documentation

There is detailed documentation included with the project's repository that can be built using `scdoc` and `go doc`.

To build the documentation, invoke the following commands.

```bash
# man page documentation
make man

# API reference documentation
make docs
```

## Building the Executable

The `magellan` tool can be built to run on bare metal. Install Go 1.26 or later,
Git, and Make, clone the repository, and then build the binary in the root
directory:

```bash
git clone https://github.com/openchami/magellan
cd magellan
make
```

The default `all` target downloads required Go dependencies as needed and builds
the `magellan` binary with version metadata. Run `make help` to see all available
targets and their configurable variables.

To use a specific Go executable, override `GO`:

```console
$ make GO=/path/to/go
```

### Building on Debian 12 (Bookworm)

Getting the `magellan` tool to work with Go 1.21 on Debian 12 may require installing the `golang-1.21` meta-package from `bookworm-backports` through `apt` along with GCC for compiling the `go-sqlite3` driver.

```bash
apt install gcc golang-1.21/bookworm-backport
```

The binary executable for the `golang-1.21` executable can then be found using `dpkg`.

```bash
dpkg -L golang-1.21-go
```

Using the correct binary, set the `CGO_ENABLED` environment variable and build the executable with `cgo` enabled:

```bash
export GOBIN=/usr/bin/golang-1.21/bin/go
go env -w CGO_ENABLED=1
go mod tidy && go build
```

This might take some time to complete initially because of the `go-sqlite3` driver, but should be much faster for subsequent builds.

### Discovery Exit Status

Use the exit status of each command before moving to the next stage. For example,
with `COLLECT_USERNAME`, `COLLECT_PASSWORD` and (if needed) `ACCESS_TOKEN` already
set in the environment. Create a fresh directory for each run so files from an
earlier run cannot be mistaken for new results:

```bash
workdir=$(mktemp -d) &&
  magellan scan "$BMC_URL" --disable-cache -F json -o "$workdir/assets.json" &&
  magellan collect --cache= -d "@$workdir/assets.json" -o "$workdir/inventory.json" &&
  magellan send -d "@$workdir/inventory.json" "$SMD_URL"
```

For a lab BMC with an untrusted TLS certificate, use `--insecure` on `scan` and
`collect` only when appropriate. For SMD with a private CA, use `send --cacert`.
For Bash pipelines, use `set -o pipefail` to retain upstream failures and
`collect --cache=` to prevent fallback to old cached assets when scan writes
nothing. `pipefail` reports failure but does not stop downstream commands from
running, so the fresh-file `&&` workflow is preferable for automation. Remove
the temporary directory after the run.

| Command | Exit `0` | Exit `1` |
| --- | --- | --- |
| `scan` | At least one configured asset was found and requested outputs succeeded. | No responsive assets, invalid settings, or a cache/output error. |
| `collect` | Every active, mapped target was collected and requested outputs succeeded. A valid ID map may explicitly exclude every target. | Any required collection fails, even if other BMCs succeeded, or input/configuration/output fails. |
| `send` | SMD returned HTTP 2xx for every endpoint request (including successful `--force-update` retries). | Invalid input/configuration, failed transport, or HTTP rejection. Earlier requests may already have succeeded. |

By exit code alone, an operator cannot distinguish an empty subnet from filtered
ports, DNS/routing or TLS failures, or a service probe that does not return HTTP
200. Having some results
does not prove the scan reached every target. `--disable-probing` detects open
ports, not Redfish services. A scan does not validate BMC credentials.
`collect` skips known PDUs, inactive assets, and unmapped hosts in a valid user ID
map. It does not publish new inventory on crawl failure; the Go API returns
partial results with a non-nil error. Optional enrichment, such as a matching
MAC address, may be unavailable, and a BMC that omits resources without an error
cannot be distinguished from one that has no such resources. `send` confirms
HTTP acceptance only; it cannot verify downstream SMD processing or persistence.

These guarantees apply to a build containing the discovery error-reporting
changes, not the published `v0.9.0` image. From the updated checkout, build with
`go build -o magellan .` or `make container FQCN=magellan:discovery-exit-status`.
Use the local image tag until a release containing the fix is published.

To validate on a real lab BMC, run `go test -tags=integration ./tests -run '^TestLiveDiscovery$' -v`
with `MAGELLAN_TEST_BMC_URL` and the collection credentials set. The test makes
one invalid-credential collection; use a lab account that can tolerate failed
authentication. Set `MAGELLAN_TEST_REJECTING_SMD_URL` to also test HTTP rejection
of invalid inventory by a real lab SMD.

### Docker

The tool can also run using Docker. There are two Dockerfiles for different build workflows:

- `Dockerfile` is a multi-stage build for local use. It builds `magellan` from
  source and copies the resulting binary into the runtime image.
- `goreleaser.dockerfile` is used by GoReleaser in CI. It expects GoReleaser to
  provide an already-built `magellan` binary.

Build the local container with Make:

```bash
make container
```

The default image is `ghcr.io/openchami/magellan:latest`. The `container` target
accepts `CONTAINER_PROG`, `CONTAINER_OPTS`, `CONTAINER_TAG`, and `FQCN`. For
example:

```bash
make container CONTAINER_PROG=podman FQCN=magellan:testing
```

This is useful when running `magellan` on a different system without installing
and building it directly with Go. [Prebuilt images](https://github.com/OpenCHAMI/magellan/pkgs/container/magellan)
are also available on `ghcr`. Images can be pulled directly from the repository:

```bash
docker pull ghcr.io/openchami/magellan:latest
```

See the ["Running with Docker"](#running-with-docker) section below about running with the Docker container.

### Arch Linux (AUR)

The `magellan` tool is in the AUR as a binary package and can be installed via your favorite AUR helper.

```bash
yay -S magellan-bin
```

> [!NOTE]
> The AUR package may not always be in sync with the latest release. It is recommended to install `magellan` from source for the latest version.

## Local checks before pushing

Before pushing changes, build the project and run the same primary checks and
test suites used for pull requests:

```bash
# Build the executable.
make

# Run static checks and tests.
make lint reuse mod unit-test integration-test
```

The `lint` target requires `golangci-lint`, and `reuse` requires the REUSE CLI.
Unit tests do not require external services. Integration tests require Docker
with Compose; the target starts the Redfish emulator, waits for it to become
healthy, and removes it after the tests finish.

Use `make lint-fix` to apply fixes supported by `golangci-lint`. Run `make help`
to see additional targets, including manual-page, container, and GoReleaser
builds.

## Usage

The sections below assume that the BMC nodes have an IP address available to query Redfish. Currently, `magellan` does not support discovery with MAC addresses although that may change in the future.

### Checking for Redfish

Before using the tool, confirm that the identified node has Redfish with `curl`. Assuming the IP address for the BMC node is `172.16.0.10`, we can send a request to see if it we get a response. You might need to pass the `-k` flag if the node uses TLS or point to the appropriate certificate.

```bash
curl -k https://172.16.0.10/redfish/v1 --cacert cacert.pem | jq
```

This should return a JSON response with general information. The output below has been truncated:

```json
{
  "@odata.context": "/redfish/v1/$metadata#ServiceRoot.ServiceRoot",
  "@odata.etag": "W/\"1715279084\"",
  "@odata.id": "/redfish/v1/",
  "@odata.type": "#ServiceRoot.v1_5_2.ServiceRoot",
  "AccountService": {
    "@odata.id": "/redfish/v1/AccountService"
  },
  "CertificateService": {
    "@odata.id": "/redfish/v1/CertificateService"
  },
  "Chassis": {
    "@odata.id": "/redfish/v1/Chassis"
  },
  ...
}
```

### BMC ID Mapping

While the `magellan collect` command collects data from RedFish servers and can produce node data suitable for use with SMD, the RedFish data has no defined way to provide BMC IDs that have the are "meaningful" with respect to location semantics that some consumers of SMD data require. SMD consumes BMC IDs in the form of XNAMEs, which are names that provide both unique identification within a cluster and the topographical location information needed to phyically identify a BMC. Since RedFish does not provide a way to communicate BMC XNAMEs or other meaningful BMC IDs, `magellan` provides a mechanism to generate meaningful BMC IDs based on an external mapping. The `--bmc-id-map` (`-m`) option to `magellan` provides this mapping either in the form of a command line JSON string or in the form of a JSON or YAML file (by prepending the path to the file with an `@` sign). The YAML form of the mapping data is as follows:

```yaml
map_key: bmc-ip-addr
id_map:
    172.21.0.1: x0c0s1b0
    172.21.0.2: x0c0s2b0
    ...
```

Where the `map_key` is the name of the attribute known to `magellan` that identifies the BMC (currently the only supported `map_key` is `bmc-ip-addr` which is the IPv4 address of the BMC) and the `id_map` section is a map between that attribute an the ID string to be passed to the consumer of the data. In the case of SMD that is an XNAME in the form:

```
x<cabinet>c<chassis>s<shelf>b<blade>
```

where `<cabinet>` is a cabinet number in the cluster, `<chassis>` is a chassis within the cabinet, `<shelf>` is the shelf within the chassis and `<blade>` is the blade within a shelf where the BMC is located. The above mapping file (minus the elipsis) will work with the example described in the [Starting the Emulator](#starting-the-emulator) section.

If you are using `magellan` within a system deployed using RIE in the [Quickstart Deployment Recipe](https://github.com/OpenCHAMI/deployment-recipes/blob/main/quickstart/README.md) you can generate a BMC ID Map with XNAMEs that match the RIE configured XNAMEs from the RIE instances running under `docker-compose`. You can do this outside of the docker containers by running this script:

```bash
#! /bin/sh
bmc_id_map() {
    echo "map_key: bmc-ip-addr"
    echo "id_map:"
    # IP Address to XNAME mappings for RIE containers
    docker ps --format json | jq -r '.Names | select(test("^rf-x"))' | while read container; do
        xname="$(docker inspect "${container}" \
           | jq -r '.[] | .NetworkSettings.Networks.quickstart_internal.Aliases[] | select(test("^x"))')"
        address="$(docker inspect "${container}" \
           | jq -r '.[] | .NetworkSettings.Networks.quickstart_internal.IPAddress')"
        echo "    ${address}: ${xname}"
    done
}
bmc_id_map
```

directing the output into a ID mapping file, then copying the ID mapping file into whatever container you are using to run `magellan` in your OpenCHAMI system an using it as follows on the magellan command line:

```bash
magellan collect --bmc-id-map @my_bmc_id_map.yaml -o nodes.yaml
```

If you have real BMCs present in your system in addition to those presented by RIE, and you want their XNAMEs to be meaningful, you will need to add each IP Address to XNAME mapping to the BMC ID Map. How you do that for any given configuration is beyond the scope of this README.

If you do not care about the meaning of XNAMEs produced by `collect` you can omit the `--bmc-id-map` (`-m`) option entirely and `collect` will generate XNAMEs algorithmically based on the IPv4 address of each BMC.

If you are using `magellan` in an application that is not OpenCHAMI and have a need for a different BMC ID mapping, you can construct a different kind of mapping file by replacing the XNAMEs with whatever your IDs should be.

> [!NOTE]
> If you do provide a BMC ID Map but some of the BMC map keys (IPv4 addresses) don't match anything in the map, those BMCs will be suppressed in the resulting data. This reflects the fact that `collect` does not know how to map those BMCs to meaningful IDs.

### Running the Tool

There are three main commands to use with the tool: `scan`, `list`, and `collect`. To see all of the available commands, run `magellan` with the `help` subcommand which will print this output:

```bash
magellan help
Redfish-based BMC discovery tool with dynamic discovery features.

Usage:
  magellan [flags]
  magellan [command]

Available Commands:
  collect     Collect system information by interrogating BMC node
  completion  Generate the autocompletion script for the specified shell
  crawl       Crawl a single BMC for inventory information
  help        Help about any command
  list        List information stored in cache from a scan
  login       Log in with identity provider for access token
  power       Get and set node power states
  scan        Scan to discover BMC nodes on a network
  secrets     Manage credentials for BMC nodes
  send        Send collected node information to specified host.
  update      Update BMC node firmware
  version     Print version info and exit

Flags:
      --access-token string    Set the access token
      --cache string           Set the scanning result cache path (default "/tmp/allend/magellan/assets.db")
  -j, --concurrency int        Set the number of concurrent processes (default -1)
  -c, --config string          Set the config file path
  -h, --help                   help for magellan
      --log-color LogColor     Set log color output (auto|on|off) (default auto)
      --log-file string        Set the path to store a log file
      --log-format LogFormat   Set the log message format (json|rfc3339|basic) (default json)
  -l, --log-level LogLevel     Set the logger log-level (debug|info|warn|error|trace|disabled) (default info)
      --secrets-backend Backend   Set the secrets backend (local|bao|vault) (default local)
  -t, --timeout int            Set the timeout for requests in seconds (default 5)

Use "magellan [command] --help" for more information about a command.

```

To start a network scan for BMC nodes, use the `scan` command. If the port is not specified, `magellan` will probe the common Redfish port 443 by default:

```bash
./magellan scan \
    --subnet 172.16.0.0 \
    --subnet-mask 255.255.255.0 \
    --output-format json \
    --cache data/assets.db
```

Alternatively, to write only JSON to stdout remove the `--cache` flag.

> [!NOTE]
> Make sure to include the `--insecure` flag if the BMC does not require TLS verification when using HTTPS.

This will scan the `172.16.0.0` subnet returning the host and port that return a response and store the results in a local cache with at the `data/assets.db` path. Additional flags can be set such as `--host` to add more hosts to scan that are not included on the subnet, `--timeout` to set how long to wait for a response from the BMC node, or `--concurrency` to set the number of requests to make concurrently with goroutines. Try using `./magellan help scan` for a complete set of options this subcommand. Alternatively, the same scan can be started using CIDR notation and with additional hosts:

```bash
./magellan scan https://10.0.0.100:5000 --subnet 172.16.0.0/24
```

Once the scan is complete, inspect the cache to see a list of found hosts with the `list` command. Make sure to point to the same database used before if you set the `--cache` flag.

```bash
./magellan list --cache data/assets.db
```

This will print a list of host information needed for the `collect` step. Set the `ACCESS_TOKEN` if necessary and invoke `magellan` again with the `collect` subcommand to query the node BMCs stored in cache.

We can then save the output and make a request with the `send` subcommand or pipe the output directly to the specified URL. The `-u/--username` and `-p/--password` flags must be set if the BMC requires basic authentication if the `--secrets-file` flag and `MASTER_KEY` environment variable is not set.

```bash
./magellan collect \
    --cache data/assets.db \
    --timeout 5 \
    --username $USERNAME \
    --password $PASSWORD \
    --output-format yaml \
    --output-file nodes.yaml \
    --cacert cacert.pem
```

This will initiate a crawler to fetch inventory data from the specified BMC host. The data can be saved, viewed, or modified from standard output by setting the `-v/--verbose` flag. Similarly, this output can also be saved by using the `-o/--output-file` flag and providing a path argument.

To make a request with the `collect` output, we specify the `-d/--data` flag for `send`. For files, use the `@` symbol before the file path. Make sure that you set the correct input format with `-f/--input-format`. Finally, specify the host as a positional argument.

```bash
magellan send -f yaml -d @nodes.yaml https://example.openchami.cluster:8443
```

This allows for modification of the data before making the request. However, be cautious as there is no data validation done before the request is made.

Alternatively, we can pass the output of `collect` into `send` using pipes. See the ["Modular Workflows"](#modular-workflows) section for more details.

```bash
# collect and send data in YAML format
magellan collect -u $USERNAME -p $PASSWORD -v -F yaml | magellan send -f yaml https://example.openchami.cluster:8443

# collect and send data using default JSON format and secret store (see below)
export MASTER_KEY=mysecret
magellan secrets store default $USERNAME:$PASSWORD
magellan collect | magellan send https://example.openchami.cluster:8443
```

This maintains the original behavior of passing the `--host` flag to `collect` with the added flexibility of having the intermediate step.

> [!TIP]
> If the `cache` flag is not set, `magellan` will use `/tmp/$USER/magellan.db` by default.

> [!TIP]
> The output of `collect` can be saved in separate directories using the `-O/--output-dir` flag. The output will be organized similar to below for the following command in YAML format:
>
> ```bash
> ./magellan collect -F yaml -v -O nodes
> nodes
> ├── x1000c1s7b0
> │   └── 1747550498.yaml
> └── x1000c1s7b1
>     └── 1747550498.yaml
> ```

#### Modular Workflows

The `magellan` CLI commands can be run in a single command or broken up to run different parts of the workflow without needing to write to the filesystem. For automation, prefer the fresh-file `&&` workflow in [Discovery Exit Status](#discovery-exit-status).

For example, the `scan`, `collect`, and `send` can be done in a single command.

```bash
# scan -> collect -> send
set -o pipefail
magellan scan --subnet 172.18.0.0/24 --port 5000 -l info -i -F json | magellan collect --cache= -f json --show-output -i | magellan send https://smd.example.com
```

Alternatively, we can run `scan -> collect` and `collect -> send` parts separately if we're only interested in performing one part of the process.

```bash
# scan -> collect
set -o pipefail
magellan scan --subnet 172.18.0.0/24 --port 5000 -l info -i -F json | magellan collect --cache= -f json --show-output -i

# collect -> send
magellan collect pdu x3000m0 x3000m1 -u admin -p initial0 | magellan send https://smd.example.com
```

> [!NOTE] See `magellan-send(1)` and `magellan-collect(1)` documentation for more info and examples.

### PDU Inventory Collection

In addition to collecting Redfish inventory from BMCs, `magellan` can also collect inventory from Power Distribution Units (PDUs) that expose a JAWS-style API. The `collect` command has a `pdu` subcommand for this purpose.

The command connects to the specified PDU host(s), gathers all outlet information, and transforms it into the nested JSON format required by SMD in OpenCHAMI.

The most common workflow is to collect from the PDU and pipe the JSON output directly to the `magellan send` command, which then POSTs the data to a running SMD instance.

```bash
# Collect from a PDU and pipe the output directly to a local SMD instance
./magellan collect pdu pdu.example.com --username admin --password "pdu-password" | ./magellan send http://localhost:27779

### Managing Secrets

When connecting to an array of BMC nodes, some nodes may have different secret credentials than the rest. These secrets can be stored and used automatically by `magellan` when performing a `collect` or a `crawl`. All secrets are encrypted and are only accessible using the same `MASTER_KEY` as when stored originally.

To store secrets using `magellan`:

1. Set the `MASTER_KEY` environment variable. This can be generated using `magellan secrets generatekey`.

```bash
export MASTER_KEY=$(magellan secrets generatekey)
```

2. Store secret credentials for hosts shown by `magellan list`. There should be no output unless an error occurred.

```bash
export bmc_host=https://172.16.0.105:443
magellan secrets store $bmc_host $bmc_username:$bmc_password
```

3. Print the list of hosts to confirm secrets are stored.

```bash
magellan secrets list
```

If you see your `bmc_host` listed in the output, that means that your secrets were stored successfully.

Additionally, if you want to see the actually contents, make sure the `MASTER_KEY` environment variable is correctly set and do the following:

```bash
magellan secrets retrieve $bmc_host
```

4. Run either a `crawl` or `collect` and `magellan` should be a do find the credentials for each host.

```bash
magellan crawl -i $bmc_host
magellan collect \
  --username $default_bmc_username \
  --password $default_bmc_password
```

If you pass arguments with the `--username/--password` flags, the arguments will override all credentials set in the secret store for each flag. However, it is possible only override a single flag (e.g. `magellan collect --username`).

> [!WARNING]
> Use the BMC URI as the `secretID`. Credential lookup tries the exact ID first, then its equivalent default-port form (`https`/443 or `http`/80), before falling back to `default`. Non-default ports remain distinct; stored IDs are not rewritten.

> [!TIP]
> You can set default fallback credentials by storing a secret with the `secretID` of "default". This is used if no `secretID` is found in the local store for the specified host. This is useful when you want to set a username and password that is the same for all BMCs with the exception of the ones specified.
>
> ```bash
> magellan secrets default $username:$password
> ```

#### Using OpenBao or Vault

Instead of the local encrypted file, `magellan` can store BMC credentials in a KV v2 secrets engine on an [OpenBao](https://openbao.org/) server or a HashiCorp Vault server. Select the backend with the global `--secrets-backend` flag (or the `SECRETS_BACKEND` environment variable); it is honored by every command that reads credentials, not just `secrets`:

```bash
# point magellan at an OpenBao server (Vault works the same with VAULT_* vars)
export BAO_ADDR=https://bao.example.com:8200
export BAO_TOKEN=$bao_token          # or BAO_ROLE_ID + BAO_SECRET_ID for AppRole

# manage credentials exactly like the local backend
magellan secrets --secrets-backend bao store https://172.16.0.105 $bmc_username:$bmc_password
magellan secrets --secrets-backend bao list

# every command honors the backend
magellan collect --secrets-backend bao -o nodes.json
```

Details:

- The KV v2 engine must be mounted at `magellan` by default; override with `BAO_MOUNT`/`VAULT_MOUNT`, and optionally store credentials below a path prefix with `BAO_PREFIX`/`VAULT_PREFIX`.
- BMC URIs (the secret IDs) are stored as base64url-encoded path segments so any URI is a valid KV path; the default credentials use the literal path `default`. The credential value is the JSON document `{"username": ..., "password": ...}` under a single `value` field.
- `BAO_CACERT`/`VAULT_CACERT` set the CA bundle for the secret manager connection (`--cacert` is used as a fallback), and `--insecure=secrets` skips TLS verification for that connection only. BMC connections are unaffected: they use the `bmc` scope of `--insecure`.
- `magellan secrets list` returns sorted IDs only, without fetching remote values. JSON/YAML output is an array of IDs, not the previous ID-to-value map. Use `secrets retrieve <ID>` to explicitly reveal credentials. The existing Go `ListSecrets()` API remains available; new backends should also implement `SecretIDLister` for CLI listing.

##### BMC credential lookup check

With OpenBao configured and credentials already stored under `https://<bmc-host>:443`, run the following against a real BMC (replace `<bmc-host>` with its address). Both commands should authenticate with the same stored credentials; the first uses HTTPS's default port. This is a read-only check and does not change BMC settings.

```console
SECRETS_BACKEND=bao magellan settings get <bmc-host> ComputerSystem
SECRETS_BACKEND=bao magellan settings get <bmc-host>:443 ComputerSystem
```

To discover system IDs, run `SECRETS_BACKEND=bao magellan settings list <bmc-host> ComputerSystem`.

The same equivalence applies to HTTP's port 80. Explicit non-default ports are never substituted. If both default-port forms have their own stored credentials, the exact ID takes precedence. This fallback applies to BMC credential lookup, not to `secrets retrieve` or `secrets remove`, which address exact stored IDs.

##### Docker walkthrough (development only)

This isolated, disposable server uses a known root token and HTTP. Use fake credentials only; neither this token nor this configuration is suitable for production. Docker must be running. Port 18200 is bound to localhost, and stopping the container discards its data.

Run from the repository root:

```bash
TEST_DIR=$(mktemp -d)
go build -o "$TEST_DIR/magellan" .
MAGELLAN="$TEST_DIR/magellan"
printf '%s\n' '{"username":"review-user","password":"fake-review-password"}' > "$TEST_DIR/credentials.json"

docker run --rm -d --name magellan-review-bao \
  -p 127.0.0.1:18200:8200 quay.io/openbao/openbao:latest \
  server -dev -dev-listen-address=0.0.0.0:8200 \
  -dev-root-token-id=magellan-review-only

(
  # Clear inherited configuration only within this subshell.
  for name in $(env | sed -n 's/^\(\(BAO\|VAULT\)_[A-Za-z0-9_]*\)=.*/\1/p'); do
    unset "$name"
  done
  export BAO_ADDR=http://127.0.0.1:18200
  export BAO_TOKEN=magellan-review-only
  export BAO_MOUNT=secret
  export SECRETS_BACKEND=bao

  curl --fail --silent --show-error --retry 10 --retry-connrefused \
    --retry-delay 1 "$BAO_ADDR/v1/sys/health"

  "$MAGELLAN" secrets store review-check \
    --input-format=json -i "$TEST_DIR/credentials.json"
  "$MAGELLAN" secrets retrieve review-check
  "$MAGELLAN" secrets list
  "$MAGELLAN" secrets list --output-format=json
  "$MAGELLAN" secrets remove review-check
)

docker stop magellan-review-bao
```

Expected: `retrieve` prints the fake username/password; `list` prints only `review-check`, and JSON listing returns `["review-check"]`. Removal deletes the secret and **all versions**. This exercises the remote CRUD integration, not BMC access, TLS, restricted policies, or AppRole renewal. Podman can replace Docker in these commands.

`-i` is the credential input file, not the destination store. With `bao`/`vault`, `--file` and `MASTER_KEY` are unused. With `local` (the default), `--file` selects the encrypted destination (default `./secrets.json`) and `MASTER_KEY` is required. The dev server already mounts KV v2 at `secret/`, whereas Magellan defaults to `magellan/`; this walkthrough explicitly selects `secret`.

##### OpenBao policies and permissions

The following HCL examples assume mount `magellan` with no prefix. Replace it with `secret` for the walkthrough. Provision policies and AppRoles using an authorized administrator; do not distribute a root token to Magellan services.

A read-only BMC consumer needs data reads. Metadata listing is separate and optional unless the identity must run `secrets list`:

```hcl
path "magellan/data/*" {
  capabilities = ["read"]
}
path "magellan/metadata/" {
  capabilities = ["list"]
}
```

For an identity explicitly authorized to manage secrets, add writes and deletion:

```hcl
path "magellan/data/*" {
  capabilities = ["create", "update", "read"]
}
path "magellan/metadata/*" {
  capabilities = ["delete"]
}
```

These management rules supplement the listing rule above. A list-only identity needs only metadata `list`, not data `read`. An administrator should narrow wildcard access to the required IDs/prefixes. For `BAO_PREFIX=team`, the listing path is `magellan/metadata/team` and data paths are `magellan/data/team/<encoded-ID>`. Non-default IDs use base64url encoding without padding; `default` is literal. `remove` deletes metadata and all versions, not merely the latest version.

##### Troubleshooting

- **403 / permission denied:** distinguish `/auth/approle/login` failure from `/data/` or `/metadata/` denial using the URL in the error. Check token validity with `bao token lookup` and permissions with `bao token capabilities <API-path-without-v1>`. Read-only service policies intentionally deny `store` and `remove`; listing IDs alone does not authorize retrieval.
- **AppRole unexpectedly unused:** nonempty `BAO_TOKEN` or `VAULT_TOKEN` takes precedence. Unset both to select AppRole. Supplied tokens are caller-managed; AppRole-issued tokens are renewed, with reauthentication when renewal ends. The deployed RoleID/SecretID must remain valid; Magellan does not rotate them.
- **Wrong mount or missing secret:** use a KV v2 mount and check `BAO_MOUNT`/`VAULT_MOUNT` and prefix. A wrong path can produce 403 or 404 depending on server policy. Listing skips subdirectories; it does not recursively traverse prefixes.
- **TLS verification errors:** configure `BAO_CACERT`/`VAULT_CACERT` (or SDK CA bytes/directory settings); `--cacert` is a fallback only. `--insecure=secrets` disables only secret-manager verification and should be limited to development. Bare `--insecure` selects BMC verification, not secret-manager verification.
- **Local path/key errors:** confirm the selected backend. `-i` does not set the local destination; use `secrets --file /path/to/secrets.json` and a valid `MASTER_KEY` for local storage. No local store path or master key is needed for OpenBao.

When sharing errors, include the failing operation and sanitized request path, but never tokens, SecretIDs, credential input files, or `retrieve` output.

#### Adding a secret store backend

Backends are pluggable through the `secrets.SecretStore` interface. To add one:

1. Implement the `secrets.SecretStore` interface (4 methods: `GetSecretByID`, `StoreSecretByID`, `ListSecrets`, `RemoveSecretByID`) in a new `pkg/secrets/<name>store.go`. Also implement `SecretIDLister.ListSecretIDs() ([]string, error)` for CLI listing; it must not fetch values. The CLI deliberately rejects stores without IDs-only support rather than falling back to value retrieval.
2. Add a `Backend` constant, e.g. `BackendFoo Backend = "foo"`, and a matching `BackendHelpMap` entry — the help map drives `--secrets-backend` shell completion automatically.
3. Add a case to `secrets.NewStore()` mapping `StoreConfig` fields to your constructor. Extend `StoreConfig` with backend-specific fields if needed (all optional; zero values must fail with a clear error, not panic).
4. Add tests mirroring `pkg/secrets/baostore_test.go` (table-driven round-trip through the 4 interface methods, plus auth/config error paths).
5. Document the backend's environment variables in this README and `man/magellan.1.sc`.

No command files change: all consumers resolve stores through `openSecretStore()`, and the flag/env wiring (`--secrets-backend`, `SECRETS_BACKEND`) is backend-agnostic.

### Filtering SMD exports

`magellan send --export-policy policy.yaml -d @inventory.json https://smd.example.com` applies exclusions only to the outgoing payload. The policy file extension selects the format (`.json`, `.yaml`, or `.yml`), independently of the inventory format. `collect` and `crawl` do not apply this policy. Enable a policy explicitly on installations that relied on the previous built-in GB200 skips.

The policy is a list of named exclusion rules. Each rule selects `ComputerSystem` or `EthernetInterface`, names a string field in the collected payload, and matches it with a Go regular expression. Use `node_id` for system IDs and `id` for interface IDs. Rules apply to interface lists under both systems and managers. Remove a rule to disable it; no rebuild is needed.

For sites that need the previous GB200 exclusions, start with this example and narrow the patterns as appropriate:

```yaml
- name: gb200-baseboard
  resource: ComputerSystem
  field: node_id
  pattern: '^HGX_Baseboard'
- name: internal-usb-interface
  resource: EthernetInterface
  field: id
  pattern: '(?i)^usb'
```

The example USB rule matches any interface ID starting with `usb`; do not use it on inventory where those interfaces should be exported. Recollect inventory produced with the old skips: omitted resources cannot be recovered from an existing file, and older interface records may not include `id`. The existing usable-address check is unchanged.

### Starting the Emulator

This repository includes a quick and dirty way to test `magellan` using a Redfish emulator with little to no effort to get running.

1. Make sure you have `docker` with Docker compose and optionally `make`.

2. Run the `emulator/setup.sh` script or alternatively `make emulator`.

This will start a flask server that you can make requests to using `curl`.

```bash
export emulator_host=https://172.21.0.2:5000
export emulator_username=root           # set in the `rf_emulator.yml` file
export emulator_password=root_password  # set in the `rf_emulator.yml` file
curl -k $emulator_host/redfish/v1/ -u $emulator_username:$emulator_password
```

...or with `magellan` using the secret store...

```bash
export MASTER_KEY=$(magellan secrets generatekey)
magellan scan --port 5000 --subnet 172.21.0.0/24
magellan secrets store default $emulator_username:$emulator_password
magellan collect -o node_info.json
```

This example should work just like running on real hardware, and produce a `node-info.json` output file that contains the collected data.

### Updating Firmware

The `magellan` tool is capable of updating firmware with using the `update` subcommand via the Redfish API. This may sometimes necessary if some of the `collect` output is missing or is not including what is expected. The subcommand expects to find a running HTTP/HTTPS server that has an accessible URL path to the firmware download. Specify the URL with the `--firmware-path` flag and the firmware type with the `--component` flag (optional) with all the other usual arguments like in the example below:

```bash
./magellan update https://172.16.0.110:443 \
  --username $bmc_username \
  --password $bmc_password \
  --firmware-path http://172.16.0.255:8005/firmware/bios/image.RBU \
```

Then, the update status can be viewed by including the `--status` flag along with the other usual arguments or with the `watch` command:

```bash
./magellan update https://172.16.0.110 \
  --status \
  --username $bmc_username \
  --password $bmc_password | jq '.'
# ...or...
watch -n 1 "./magellan update https://172.16.0.110 --status --username $bmc_username --password $bmc_password | jq '.'"
```

### Managing Power

The `magellan power` tool facilitates control of node power states by identifying and communicating with the specified node(s)' controlling BMC.
As such, it requires a `collect` to be performed before it can translate a node name into a particular ComputerSystem within the correct BMC.
(For now, `collect` output should be saved to a file, and passed to `power` via the `-f/--inventory-file` flag. Support for retrieving inventory from SMD will be added soon.)

Power control is accomplished via the Redfish [Reset action](https://pkg.go.dev/github.com/stmcginnis/gofish/schemas#ComputerSystem.Reset), which supports various types of resets.
The supported reset types depend on BMC firmware implementation, and can be queried with the `-l/--list-reset-types` flag.
Once the desired reset type is identified, it can be applied via the `-r/--reset-type` flag.

```bash
# get power state
./magellan power x1000c0s0b3n0
# perform a particular type of reset
./magellan power x1000c0s0b3n0 -r On
./magellan power x1000c0s0b3n0 -r PowerCycle
# list supported reset types
./magellan power x1000c0s0b3n0 -l
```

All `power` commands demonstrated here can accept additional options and multiple target nodes, for example `magellan power -u USER -p PASS -f collect.json x1000c0s0b3n0 x1000c0s0b3n1 x1000c0s0b3n2`.
These options are omitted from the examples above for clarity.

### Configuring BMC Settings

The `magellan settings` command provides read and write access to BMC configuration through the Redfish API. Supported configuration categories include network protocols (SSH, HTTPS, IPMI, NTP, etc.), ethernet interfaces (IP addresses, MAC addresses, DHCP), computer system settings (boot order, asset tag), manager properties, and BMC user accounts.

The `list` and `get` subcommands query the BMC directly and let you walk down the settings tree as deeply as the BMC schema allows. `list` shows the categories, items, and properties that are actually present on the BMC; `get` reads the value at a given path.

```bash
# list the setting categories present on a BMC
magellan settings list 172.16.0.105

# list the network protocols present on a BMC
magellan settings list 172.16.0.105 NetworkProtocol

# list the properties of the SSH protocol
magellan settings list 172.16.0.105 NetworkProtocol SSH

# walk deeper into a nested structure on the first computer system
magellan settings list 172.16.0.105 ComputerSystem default Boot

# get SSH protocol settings from a BMC
magellan settings get 172.16.0.105 NetworkProtocol SSH

# get a nested computer system property from the first system
magellan settings get 172.16.0.105 ComputerSystem default Boot BootOrder

# set SSH protocol settings
magellan settings set 172.16.0.105 NetworkProtocol SSH '{"ProtocolEnabled":true,"Port":22}'

# get the first ethernet interface
magellan settings get 172.16.0.105 EthernetInterface 0

# update a property on a specific computer system
magellan settings set 172.16.0.105 ComputerSystem <system-id> AssetTag rack-12-node-4

# get a property from the default manager
magellan settings get 172.16.0.105 Manager default FirmwareVersion

# get all BMC user accounts
magellan settings get 172.16.0.105 Accounts

# factory reset the BMC manager
magellan settings reset 172.16.0.105

# factory reset preserving network settings
magellan settings reset 172.16.0.105 --preserve-config PreserveNetwork
```

There is no upper limit on the number of property arguments: `list` and `get` walk as deep into nested settings as the BMC exposes (for example, `get <node> ComputerSystem default Boot BootOrder`). Computer systems and managers can be selected by ID or name, or with `default` for the first resource. The `set` command accepts a single property and a value; the `reset` command reports an error if the BMC does not support resetting to defaults via `Manager.ResetToDefaults` or does not support the requested `--preserve-config` type.

The `get` and `set` commands support a direct BMC address (IP or hostname) as the node argument, or a node identifier from a previous `collect` inventory when used with the `--inventory-file` flag. Use `--input-format` to select JSON or YAML inventory input independently of the `get` command's output format. ComputerSystem and Manager operations accept a resource ID or name, or `default` to select the first resource. Credentials can be provided via `--username` and `--password` flags or from a secrets file.

#### Rotating a BMC Account Password

`secrets rotate-account` reads the replacement password from `MAGELLAN_NEW_PASSWORD` by default, independently of the backend used for the current BMC credential. If that variable is unset, it can read a replacement credential from Magellan's local encrypted secrets file using `--new-password-secret-id`. After the BMC change is verified, Magellan updates the current credential in the selected backend (`local`, `bao`, or `vault`).

The current credential must be stored under the exact BMC endpoint, including any explicitly specified port. The global `--timeout` bounds each Redfish request and must be positive. Before testing on hardware, ensure independent administrator access is available and retain the replacement password independently. If credential-store finalization returns an error, the stored state is uncertain. Check the stored credential before attempting another rotation; if a pending record remains, use `secrets recover-rotation`.

For example, rotate while using OpenBao for the current BMC credential. Read the new password without echo, then pass it only in the environment of the Magellan process:

```bash
read -r -s -p 'New BMC password: ' new_bmc_password
printf '\n'
MAGELLAN_NEW_PASSWORD="$new_bmc_password" \
  magellan --secrets-backend bao secrets rotate-account 172.24.0.3 2
unset new_bmc_password
```

Environment variables are inherited by child processes and may be visible to
privileged local users while Magellan is running. For workflows that prefer
encrypted-at-rest replacement input, leave `MAGELLAN_NEW_PASSWORD` unset and use
`--new-password-secret-id` with `--new-password-secrets-file`; the entry uses the
normal credential JSON shape and its `password` field is used.

If the Redfish PATCH returns an error or times out, the BMC may still have
applied the change even though Magellan received no definitive response. The
pending rotation record keeps both the previous and proposed credential in the
selected store. Do not retry `secrets rotate-account` blindly; run `secrets
recover-rotation <bmc>` instead. Recovery commits the new credential if it
authenticates, or retries the PATCH if only the previous credential
authenticates. If neither works, the pending record remains and independent
administrator access is required to inspect or reset the account. After a
store-write error, inspect the stored state first; recovery is appropriate only
if the pending record remains.

> [!WARNING]
> `secrets retrieve` prints the raw stored record. While a rotation is pending,
> a single retrieval shows both the active and the proposed password. For
> example, a fake record looks like this:
>
> ```json
> {
>   "username": "review-user",
>   "password": "previous-password",
>   "pending_rotation": {
>     "account_id": "2",
>     "new_password": "proposed-password"
>   }
> }
> ```
>
> After the pending password is verified and the rotation is finalized, the
> pending record is removed and `retrieve` shows only the active credential.
> `secrets list` prints IDs only.

Run only one rotation writer per BMC at a time. The process-local lock does not
coordinate separate Magellan processes, including daemon requests and CLI
invocations.

See `magellan-secrets(1)` for more details.

### Daemon Mode

The `magellan` tool can operate as a long-lived REST service, allowing other OpenCHAMI components to delegate discovery, inventory, and power operations to it without needing to implement their own BMC connection logic.

To start the daemon, use the `serve` subcommand:

```bash
magellan serve --port 8500 --secrets-file /path/to/secrets.json
```

By default, the server binds to all interfaces. You can secure the API by providing TLS certificates and requiring a static bearer token:

```bash
magellan serve \
    --port 8500 \
    --tls-cert cert.pem \
    --tls-key key.pem \
    --auth-token "your-secure-token"
```

Once running, the API accepts standard HTTP requests. For example, to retrieve the power state of a BMC:

```bash
curl -H "Authorization: Bearer your-secure-token" \
     "https://localhost:8500/v1/power?bmc=https://172.16.0.10&system=Node0"

```

### Getting an Access Token

When running `magellan serve` with `--auth-token`, clients must authenticate using a Bearer token in the `Authorization` header. For simple testing, you can generate a token using [tokensmith](https://github.com/OpenCHAMI/tokensmith):

```bash
# Generate a token (valid for 1 hour)
token=$(tokensmith --duration 1h)

# Use with curl
curl -H "Authorization: Bearer $token" \
     "https://localhost:8500/v1/power?bmc=https://172.16.0.10&system=Node0"
```

Account rotation is also available through the daemon when both TLS
certificates and `--auth-token` are configured. These endpoints require an
HTTPS request and a bearer token. Rotation requests identify a replacement
credential already in the daemon's configured secret store; they never send a
password in the HTTP body:

```bash
curl --fail --show-error --cacert ca.pem \
  -H "Authorization: Bearer $token" \
  -H 'Content-Type: application/json' \
  https://localhost:8500/v1/accounts/rotate \
  -d '{"bmc":"https://172.24.0.3","accountId":"2","replacementSecretId":"next-test-password"}'
```

To resume an interrupted rotation, call `POST /v1/accounts/recover-rotation`
over HTTPS with the same bearer token and `{"bmc":"https://172.24.0.3"}`.
See `magellan-serve(1)` for request fields and response behavior.

### Running with Docker

The `magellan` tool can be run in a Docker container after pulling the latest image:

```bash
docker pull ghcr.io/openchami/magellan:latest
```

Then, run or the binary in the container:

```bash
docker run -it --rm ghcr.io/openchami/magellan:latest /magellan scan --subnet 172.16.0.0 --subnet-mask 255.255.255.0
docker run -it --rm ghcr.io/openchami/magellan:latest /magellan collect --secrets-file /tmp/magellan/secrets.json -i -F yaml -o /tmp/magellan/inventory.yaml
docker run -it --rm ghcr.io/openchami/magellan:latest /magellan send https://demo.openchami.cluster:8443/hsm/v2 -F yaml -d@/tmp/magellan/inventory.yaml
```

### Environment Variables

The `magellan` CLI tool allows configuring its flags using environment variables. These are automatically parsed based on the flag names, with dots (`.`) and hyphens (`-`) converted to underscores (`_`), and fully capitalized.

| Command(s) | CLI Flag / Config Key | Environment Variable | Description |
| :--- | :--- | :--- | :--- |
| **Global** | `--concurrency` | `CONCURRENCY` | Sets the number of concurrent processes |
| **Global** | `--timeout` | `TIMEOUT` | Sets the timeout for requests in seconds |
| **Global** | `--log-level` | `LOG_LEVEL` | Sets the logger log-level (debug, info, warn, etc.) |
| **Global** | `--log-format` | `LOG_FORMAT` | Sets the log message format (json, rfc3339, basic) |
| **Global** | `--log-color` | `LOG_COLOR` | Sets log color output (auto, on, off). The `NO_COLOR` environment variable overrides every mode, including `on` |
| **Global** | `--access-token` | `ACCESS_TOKEN` | Sets the access token |
| **Global** | `--cache` | `CACHE` | Sets the scanning result cache path (takes precedence over stdin when set) |
| **Global** | `--config`, `-c` | `CONFIG` | Sets the config file path |
| **Global** | `--secrets-backend` | `SECRETS_BACKEND` | Sets the secret store backend (local, bao, vault) |
| **scan** | `--port` | `SCAN_PORTS` | Adds additional ports to scan |
| **scan** | `--scheme` | `SCAN_SCHEME` | Sets the default scheme to use (e.g., https) |
| **scan** | `--protocol` | `SCAN_PROTOCOL` | Sets the default protocol to use (e.g., tcp) |
| **scan** | `--subnet` | `SCAN_SUBNETS` | Adds subnets to scan |
| **scan** | `--subnet-mask` | `SCAN_SUBNET_MASKS` | Sets the default subnet mask |
| **scan** | `--disable-probing` | `SCAN_DISABLE_PROBING` | Disables probing found assets for Redfish services |
| **scan** | `--disable-cache` | `SCAN_DISABLE_CACHE` | Disables saving found assets to cache |
| **scan** | `--insecure`, `-i` | `SCAN_INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **scan** | `--output-format`, `-F` | `SCAN_OUTPUT_FORMAT` | Sets the output format (json, yaml) |
| **scan** | `--output`, `-o` | `SCAN_OUTPUT` | Sets the output file path (for json/yaml formats) |
| **collect** | `--protocol` | `COLLECT_PROTOCOL` | Sets the protocol used to query |
| **collect** | `--output-file` | `COLLECT_OUTPUT_FILE` | Sets the path to store collection data in a single file |
| **collect** | `--output-dir` | `COLLECT_OUTPUT_DIR` | Sets the path to store collection data using HIVE partitioning |
| **collect** | `--username` | `COLLECT_USERNAME` | Sets the master BMC username |
| **collect** | `--password` | `COLLECT_PASSWORD` | Sets the master BMC password |
| **collect** | `--secrets-file` | `COLLECT_SECRETS_FILE` | Sets path to the node secrets file |
| **collect** | `--insecure` | `COLLECT_INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **collect** | `--show-output` | `COLLECT_SHOW_OUTPUT` | Shows the output of a collect run |
| **collect** | `--input-format` | `COLLECT_INPUT_FORMAT` | Sets the default input data format |
| **collect** | `--output-format` | `COLLECT_OUTPUT_FORMAT` | Sets the default output data format |
| **collect** | `--bmc-id-map` | `COLLECT_BMC_ID_MAP` | Sets the BMC ID mapping |
| **crawl** | `--insecure` | `CRAWL_INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **crawl** | `--show-output` | `CRAWL_SHOW_OUTPUT` | Show the hardware inventory found from BMC |
| **power** | `--cacert` | `POWER_CACERT` / `CACERT` | Sets the path to CA cert file |
| **power** | `--format` | `POWER_FORMAT` / `FORMAT` | Sets the output format |
| **power** | `--list-reset-types` | `LIST_RESET_TYPES` | Lists supported Redfish reset types |
| **power** | `--reset-type` | `RESET_TYPE` | Redfish reset type to perform |
| **power** | `--inventory-file` | `INVENTORY_FILE` | YAML file containing node inventory |
| **power** | `--vendor` | `POWER_VENDOR` | Forces a vendor plugin (generic\|hpe\|dell\|supermicro\|cray\|lenovo) |
| **serve** | `--host` | `SERVER_HOST` / `HOST` | Host/IP to bind (default: all interfaces) |
| **serve** | `--port` | `SERVER_PORT` / `PORT` | Port to listen on (default: 8500) |
| **serve** | `--tls-cert` | `SERVER_TLS_CERT` / `TLS_CERT` | Path to TLS certificate (enables HTTPS with --tls-key) |
| **serve** | `--tls-key` | `SERVER_TLS_KEY` / `TLS_KEY` | Path to TLS private key |
| **serve** | `--auth-token` | `SERVER_AUTH_TOKEN` / `AUTH_TOKEN` | Bearer token required for /v1 routes |
| **serve** | `--secrets-file` | `SECRETS_FILE` | Path to the node secrets file |
| **serve** | `--insecure`, `-i` | `INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **serve** | `--vendor` | `SERVER_VENDOR` | Forces a vendor plugin (generic\|hpe\|dell\|supermicro\|cray\|lenovo) |
| **settings** | `--inventory-file` | `SETTINGS_INVENTORY_FILE` | File containing node inventory |
| **settings** | `--input-format` | `SETTINGS_INPUT_FORMAT` | Sets the inventory input format (json, yaml) |
| **settings** | `--username` | `SETTINGS_USERNAME` | Sets the master BMC username |
| **settings** | `--password` | `SETTINGS_PASSWORD` | Sets the master BMC password |
| **settings** | `--secrets-file` | `SETTINGS_SECRETS_FILE` | Sets the secrets file with BMC credentials |
| **settings** | `--insecure` | `SETTINGS_INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **settings** | `--cacert` | `SETTINGS_CACERT` | Sets the path to CA cert file |
| **settings** | `--preserve-config` | `SETTINGS_PRESERVE_CONFIG` | Preserve settings during reset |
| **update** | `--scheme` | `UPDATE_SCHEME` | Sets the transfer protocol |
| **update** | `--firmware-uri` | `UPDATE_FIRMWARE_URI` | Sets the URI to retrieve the firmware |
| **update** | `--status` | `UPDATE_STATUS` | Gets the status of the update |
| **update** | `--insecure` | `UPDATE_INSECURE` | TLS verification scope (none, bmc, secrets, both; `true`/`false` accepted) |
| **secrets** | `--file` | `SECRETS_FILE` | Sets the secrets file with BMC credentials |
| **secrets** | `--input-format` | `SECRETS_INPUT_FORMAT` | Sets the input format for the secrets file |
| **secrets** | `--input-file` | `SECRETS_INPUT_FILE` | Sets the file to read as input |
| **secret store** | — | `BAO_ADDR` / `VAULT_ADDR` | URL of the OpenBao/Vault server (bao/vault backends) |
| **secret store** | — | `BAO_TOKEN` / `VAULT_TOKEN` | Caller-managed token used to authenticate; Magellan does not renew supplied tokens |
| **secret store** | — | `BAO_ROLE_ID` + `BAO_SECRET_ID` (or `VAULT_*`) | AppRole credentials, used when no token is set; issued tokens are renewed and login is retried when renewal ends. Keep the deployed SecretID valid; Magellan does not rotate it |
| **secret store** | `--cacert` | `BAO_CACERT` / `VAULT_CACERT` | CA bundle for the secret manager TLS connection |
| **secret store** | — | `BAO_MOUNT` / `VAULT_MOUNT` | KV v2 mount path (default: magellan) |
| **secret store** | — | `BAO_PREFIX` / `VAULT_PREFIX` | Path prefix below the mount |
| **secret store** | — | `BAO_LOGIN_PATH` / `VAULT_LOGIN_PATH` | AppRole login path (default: auth/approle/login) |

> [!NOTE]
> Due to how configuration defaults and bindings are resolved in `magellan`, some flags accept both a global variable and a command-specific variable (e.g. `--password` under `collect` accepts both `PASSWORD` and `COLLECT_PASSWORD`).

> [!TIP]
> Environment variables that take multiple arguments (like `SCAN_SUBNETS` or `SCAN_PORTS`) should have their values delimited by a comma `,` (e.g. `SCAN_PORTS=5000,5001`).

## How It Works

At its core, `magellan` is designed to do three basic things:

1. Scan for BMC nodes in cluster available on a network
2. Query information about each BMC node through Redfish API
3. Store queried information into a system management database

First, the tool performs a scan to find running services on a network. This is done by sending a raw TCP packet to all specified hosts (either IP or host name) and taking note which services respond. At this point, `magellan` has no way of knowing whether this is a Redfish service or not, so another HTTP request is made to verify. Once the BMC responds with an OK status code, `magellan` will store the necessary information in a local cache database to allow collecting more information about the node later. This allows for users to only have to scan their cluster once to find systems that are currently available and scannable.

Next, the tool queries information about the BMC node using `gofish` API functions, but requires access to BMC node found in the scanning step mentioned above to work. If the node requires basic authentication, a user name and password is required to be supplied as well. Once the BMC information is retrieved from each node, the info is aggregated and place either in a file or on standard output which can be read by the `magellan send` command which makes an HTTP request to an SMD instance to store the data. This can be done in a command line pipeline in the shell or Optionally, the information can be written to disk for inspection and debugging purposes.

In summary, `magellan` needs at minimum the following configured to work on each node:

1. Available Redfish service with its known host and port
2. A running instance of SMD service with its known host and port
3. Docker to pull and run containers or Go to build binaries

## TODO

See the [issue list](https://github.com/openchami/magellan/issues) for plans for `magellan`. Here is a list of other features left to add, fix, or do (and some ideas!):

* [X] Confirm loading different components into SMD
* [X] Add ability to set subnet mask for scanning
* [ ] Add ability to scan with other protocols like LLDP and SSDP
* [X] Add more debugging messages with the `-v/--verbose` flag
* [X] Separate `collect` subcommand with making request to endpoint
* [X] Support logging in with `opaal` to get access token
* [X] Support using CA certificates with HTTP requests to SMD
* [X] Add tests for the regressions and compatibility
* [X] Clean up, remove unused, and tidy code (first round)
* [X] Add `secrets` command to manage secret credentials
* [ ] Add server component to make `magellan` a micro-service

## Copyright

Copyright

© 2023 Triad National Security, LLC. All rights reserved. This program was produced under U.S. Government contract 89233218CNA000001 for Los Alamos National Laboratory (LANL), which is operated by Triad National Security, LLC for the U.S. Department of Energy/National Nuclear Security Administration. All rights in the program are reserved by Triad National Security, LLC, and the U.S. Department of Energy/National Nuclear Security Administration. The Government is granted for itself and others acting on its behalf a nonexclusive, paid-up, irrevocable worldwide license in this material to reproduce, prepare derivative works, distribute copies to the public, perform publicly and display publicly, and to permit others to do so.
