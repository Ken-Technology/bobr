# Catalog files

`compose.yaml` mounts this folder read-only at `/catalog` in the bobr container (`BOBR_CATALOG_DIR`), and a `file` catalog source names a file in it by its `location`. The file format is in [docs/catalog-file.md](../docs/catalog-file.md).
