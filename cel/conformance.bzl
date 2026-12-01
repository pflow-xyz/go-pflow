"""Per-net CEL conformance test targets.

One go_test per net in testdata/conformance.json, named conformance_<net> with
every non-alphanumeric character of the net id replaced by "_":

    //cel:conformance_pflow_ERC20         pflow/ERC20
    //cel:conformance_go_pflow_ERC20Token go-pflow/ERC20Token

A genrule (:conformance_vectors) splits the file with //cel/internal/vectorsplit
into one slice per net, and each target reads only its own slice (env
CEL_CONFORMANCE_VECTORS). A slice holds only its net's vectors, so editing one
net's vectors changes one slice, and Bazel re-runs that net's target and serves
the others from cache. The test source is conformance_vectors_test.go alone;
the file's sha256 pin lives in conformance_test.go (//cel:cel_test), so a new
pin does not invalidate the per-net targets either.

The split fails when CONFORMANCE_NETS and the file's nets differ, so a net
added upstream (pflow-rs gen_conformance) cannot go untested: add it here.
"""

load("@io_bazel_rules_go//go:def.bzl", "go_test")

# pflow_tokenmodel::standards::all() in pflow-rs: the canonical contract set,
# in its order. Each is one row of the standard x backend matrix (docs/bazel.md).
STANDARD_NETS = [
    "pflow/Ownable",
    "pflow/AccessControl",
    "pflow/AccessControlEnumerable",
    "pflow/ERC20",
    "pflow/ERC721",
    "pflow/ERC1155",
    "pflow/ERC2612",
    "pflow/ERC1363",
    "pflow/ERC4626",
    "pflow/ERC4907",
    "pflow/ERC5192",
    "pflow/ERC5725",
    "pflow/ZKPoll",
    "pflow/Combined",
]

# The frozen nets the vectors kept from version 1: go-pflow's and bitwrap-io's
# ERC examples (pflow_tokenmodel::erc) and pflow-cel's own Gate and Shop.
LEGACY_NETS = [
    "go-pflow/ERC20Token",
    "go-pflow/ERC721Token",
    "go-pflow/ERC1155Token",
    "bitwrap/ERC20",
    "bitwrap/ERC721",
    "bitwrap/ERC1155",
    "bitwrap/ERC4626",
    "bitwrap/ERC5725",
    "bitwrap/ZKPoll",
    "bitwrap/Combined",
    "pflow-cel/Gate",
    "pflow-cel/Shop",
]

CONFORMANCE_NETS = STANDARD_NETS + LEGACY_NETS

def net_slug(net):
    """pflow/ERC20 -> pflow_ERC20; go-pflow/ERC20Token -> go_pflow_ERC20Token."""
    return "".join([c if c.isalnum() else "_" for c in net.elems()])

def _slice(net):
    return "vectors/%s.json" % net_slug(net)

def cel_conformance_tests(name = "conformance", vectors = "testdata/conformance.json"):
    """Declares the split genrule, a go_test per net, and test suites.

    Suites: :<name> (every net), :<name>_standards (STANDARD_NETS),
    :<name>_legacy (LEGACY_NETS).

    Args:
      name: prefix of every target.
      vectors: the whole conformance file.
    """
    native.genrule(
        name = name + "_vectors",
        srcs = [vectors],
        outs = [_slice(n) for n in CONFORMANCE_NETS],
        cmd = "$(execpath //cel/internal/vectorsplit) -in $(location %s) %s" % (
            vectors,
            " ".join(["'%s=$(location %s)'" % (n, _slice(n)) for n in CONFORMANCE_NETS]),
        ),
        tools = ["//cel/internal/vectorsplit"],
    )

    for net in CONFORMANCE_NETS:
        go_test(
            name = "%s_%s" % (name, net_slug(net)),
            size = "small",
            srcs = ["conformance_vectors_test.go"],
            data = [_slice(net)],
            embed = [":cel"],
            env = {
                # Relative to the test's working directory, this package in
                # its runfiles, where the genrule's outputs are laid out.
                "CEL_CONFORMANCE_VECTORS": _slice(net),
                "CEL_CONFORMANCE_NET": net,
            },
            tags = ["conformance"],
        )

    native.test_suite(
        name = name + "_standards",
        tests = ["%s_%s" % (name, net_slug(n)) for n in STANDARD_NETS],
    )
    native.test_suite(
        name = name + "_legacy",
        tests = ["%s_%s" % (name, net_slug(n)) for n in LEGACY_NETS],
    )
    native.test_suite(
        name = name,
        tests = [":cel_test"] + ["%s_%s" % (name, net_slug(n)) for n in CONFORMANCE_NETS],
    )
