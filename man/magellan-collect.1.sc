MAGELLAN-COLLECT(1) "OpenCHAMI" "Manual Page for magellan-collect"

# NAME

magellan-collect - Retrieve Redfish data from scanned BMC nodes

# SYNOPSIS

magellan collect [OPTIONS]++
magellan collect pdu [OPTIONS] _host_...

# EXAMPLES

// basic collect after scan without making a follow-up request++
magellan collect --cache ./assets.db --cacert ochami.pem -o nodes.yaml -t 30

// set username and password for all nodes and produce the collected++
// data in a file called 'nodes.yaml'++
magellan collect -u $bmc_username -p $bmc_password -o nodes.yaml

// run a collect using secrets from the secrets manager++
export MASTER_KEY=$(magellan secrets generatekey)++
magellan secrets store $node_creds_json -f nodes.json++
magellan collect -o nodes.yaml

// Collect inventory from a single PDU using credentials++
magellan collect pdu x3000m0 --username admin --password initial0

// Collect from multiple PDUs and send to SMD++
magellan collect pdu x3000m0 x3000m1 -u admin -p initial0 | magellan send https://smd.example.com

// Pipe scan into collect without falling back to a cache
set -o pipefail
magellan scan --subnet 172.18.0.0/24 --port 5000 -l info -i -F json | ./magellan collect --cache= -f json --show-output -i

// Complete flow combined as a single line
magellan scan --subnet 172.18.0.0/24 --port 5000 -l info -i -F json | ./magellan collect --cache= -f json --show-output -i | magellan send https://smd.example.com

For automation, prefer fresh output files and chain commands with &&. Pipefail
reports failure but does not stop downstream commands from running.

# FLAGS

*-m, --bmc-id-map* (_data_ | @_path_)
	Set the BMC ID mapping from raw JSON data or use @<path> to specify a file
	path. The specified file can either be JSON or YAML and is determined by the
	file extension.

	An example of a valid BMC ID map would look like the following specified in
	YAML format:

	```
	# map.yaml
	map_key: bmc-ip-addr
	id_map:
		172.21.0.1: x0c0s1b0
		172.21.0.2: x0c0s2b0
		...
	```

*--force-update*
	Set this flag to force updating the *RedfishEndpoint*s, *Component*s, and
	*ComponentEndpoint*s in SMD. This is done by making seperate requests to
	remove and then re-create the objects whenever a 409 is received from the
	initial response.

*-f, --input-format* _format_
	Set the data format used for STDIN for the collection input.

	STDIN is only read when it is piped or redirected; it is never read from a
	terminal. When *--cache* is set explicitly it takes precedence over STDIN
	and is read even when STDIN is a pipe (see *magellan*(1)).

	Supported values _format_ are:

		- _json_ (default)
		- _yaml_
	
	STDIN expects the following values to be specified. These values are usually
	found from running a scan.

	*host* - Host of the remote asset.
	*port* - Port of the remote asset.
	*protocol* - Protocol TCP or UDP. (tcp|udp)
	*state* - State of the remote asset. (true|false)
	*timestamp* - Last time the remote asset was scanned or pinged.
	*service_type* - Type of service. (Redfish|PDU)

*-i, --insecure* _scope_
	Skip TLS certificate verification during hardware inventory collection, for
	the given scope: *none* (verify everywhere, the default), *bmc* (BMC
	connections), *secrets* (the secret manager connection), or *both*. The
	bare form *-i*/*--insecure* (and the *true* alias) means *bmc*; *false*
	means *none*.

*-F, --output-format* _format_
	Set the data format used for the collection output. This value is overridden
	whenever a file is specified with *--output-file* with a file extension

	Supported values _format_ are:

		- _json_ (default)
		- _yaml_

*-O, --output-dir* _path_
	Set the path to store collection data using the HIVE partitioning strategy.

	For example, after running *collect* and specifying the *--output-dir* flag
	with a value of *nodes* for _path_, we get output with the following structure:

	```
	nodes
	├── x1000c1s7b0
	│   └── 1747550498.yaml
	└── x1000c1s7b1
		└── 1747550498.yaml
	```

	Notice that the output is separated by host and then timestamp. If the command
	is ran again in the same environment, we should get the same structure but
	with more files per node (assuming no nodes are added or removed).

	See https://duckdb.org/docs/stable/data/partitioning/hive_partitioning.html#hive-partitioning
	for more information on the HIVE partitioning strategy.

*-o, --output-file* _path_
	Set the path to store collection data in a single file. This will take the
	output that is normally printed to standard output and write it to a file as
	one of the specified formats with *--output-format*.

	Additionally, this file can be specified as input for the *send* command. See
	*magellan-send*(1) for details.

*-p, --password* _value_
	Set the password to _value_ used for basic authentication to the BMC node.
	When this flag is set, the value overrides all of the values loaded from the
	secrets file.

*--protocol* _type_
	Set the protocol used to make requests. The default value for _type_ is "tcp".

*--secrets-file* _path_
	Set path to a secrets file.

	Requires the *MASTER_KEY* environment variable to be set. This can be set by
	generating a new key with the *magellan secrets generatekey* command.

	Credentials from the secrets file can only be accessed using the same key
	initially used to store the credential.

	See *magellan-secrets*(1) for more details.

*--show-output*
	Show the output of a collect run. The output will only include logging
	messages unless this is set to *true*.

*-u, --username* _value_
	Set the username to _value_ used for basic authentication to the BMC node.
	When this flag is set, the value overrides all of the values loaded from the
	secrets file.


See *magellan*(1) for information about global flags and environment variables used for all commands.

# COMMANDS

These are the subcommands for *collect*:

*pdu* _host_,... [-u _username_] [-p _password]
	Retrieve PDU-related data using JAWS instead of Redfish service. The _host_
	argument expects a list of valid URI strings. A request is made to each of
	the _host_ provided similar to the base *collect* command and returns a list
	of dictionaries.

	*-p, --password* _value_
		Set the password to _value_ used for basic authentication to the PDU node.

	*-u, --username* _value_
		Set the username to _value_ used for basic authentication to the PDU node.

# AUTHOR

Written by David J. Allen and maintained by the OpenCHAMI developers.

# SEE ALSO

*magellan*(1), *magellan-scan*(1), *magellan-list*(1), *magellan-send*(1), *magellan-secrets*(1)

; Vim modeline settings
; vim: set tw=80 noet sts=4 ts=4 sw=4 syntax=scdoc:
