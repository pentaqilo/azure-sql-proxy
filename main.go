package main

import "azure-sql-proxy/internal/cli"

var version = "dev"

func main() { cli.Run(version) }
