#!/bin/sh
# Generate a Homebrew formula from the two macOS release archives.
set -eu
repo=${1:?GitHub owner/repository}
tag=${2:?release tag}
v=${tag#v}
checksum() { shasum -a 256 "dist/azure-sql-proxy_${v}_darwin_$1.tar.gz" | cut -d' ' -f1; }
arm=$(checksum arm64)
intel=$(checksum amd64)
test -n "$arm" && test -n "$intel" || exit 1
cat <<RUBY
class AzureSqlProxy < Formula
  desc "Local Azure SQL proxy with Entra authentication"
  homepage "https://github.com/$repo"
  version "$v"
  depends_on :macos
  on_arm do
    url "https://github.com/$repo/releases/download/$tag/azure-sql-proxy_${v}_darwin_arm64.tar.gz"
    sha256 "$arm"
  end
  on_intel do
    url "https://github.com/$repo/releases/download/$tag/azure-sql-proxy_${v}_darwin_amd64.tar.gz"
    sha256 "$intel"
  end
  def install
    bin.install "azure-sql-proxy"
  end
  test do
    system bin/"azure-sql-proxy", "--version"
  end
end
RUBY
