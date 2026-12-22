class Relaymesh < Formula
  desc "Hybrid, mostly-autonomous multi-agent coordination platform"
  homepage "https://github.com/mikky00B/RelayMesh"
  version "0.1.0"
  license "Apache-2.0"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/mikky00B/RelayMesh/releases/download/v0.1.0/relaymesh_0.1.0_darwin_arm64.tar.gz"
      sha256 "REPLACE_WITH_SHA256_FROM_CHECKSUMS_TXT"
    else
      url "https://github.com/mikky00B/RelayMesh/releases/download/v0.1.0/relaymesh_0.1.0_darwin_amd64.tar.gz"
      sha256 "REPLACE_WITH_SHA256_FROM_CHECKSUMS_TXT"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/mikky00B/RelayMesh/releases/download/v0.1.0/relaymesh_0.1.0_linux_arm64.tar.gz"
      sha256 "REPLACE_WITH_SHA256_FROM_CHECKSUMS_TXT"
    else
      url "https://github.com/mikky00B/RelayMesh/releases/download/v0.1.0/relaymesh_0.1.0_linux_amd64.tar.gz"
      sha256 "REPLACE_WITH_SHA256_FROM_CHECKSUMS_TXT"
    end
  end

  def install
    bin.install "relayd"
    bin.install "relay-cloud"
    bin.install "relay-conformance"
  end

  test do
    assert_match "RelayMesh local daemon", shell_output("#{bin}/relayd --help")
    assert_match "conformance", shell_output("#{bin}/relay-conformance --help")
  end
end
