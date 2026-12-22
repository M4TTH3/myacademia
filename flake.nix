{
  description = "myacademia: the development toolchain and the container's runtime";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      each = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      # Go and Node build the server and the web app. Go switches itself to
      # the release go.mod names when nixpkgs lags.
      toolchain = pkgs: [
        pkgs.go_1_27
        pkgs.nodejs_26
      ];

      # poppler-utils without cairo, glib, curl, nss, lcms and libtiff, which
      # pdfinfo, pdftoppm and pdftotext do not need. It is built from source,
      # once per nixpkgs update. Its own test suite is skipped.
      poppler =
        pkgs: (pkgs.poppler-utils.override { minimal = true; }).overrideAttrs { doCheck = false; };

      # What the server runs besides itself: jj keeps the vault's history,
      # git and ssh push it to a repository, and poppler renders slides for
      # Claude.
      tools = pkgs: [
        pkgs.jujutsu
        pkgs.gitMinimal
        pkgs.openssh
        (poppler pkgs)
      ];
    in
    {
      devShells = each (pkgs: {
        # nix develop: everything to build, test and run the server.
        default = pkgs.mkShellNoCC {
          packages = toolchain pkgs ++ tools pkgs;
          CGO_ENABLED = "0";
        };
        # nix develop .#build: only what the image's build stage needs.
        build = pkgs.mkShellNoCC {
          packages = toolchain pkgs;
          CGO_ENABLED = "0";
        };
      });

      # The container's root filesystem, without the server: the tools and
      # busybox (for the health check) in /usr/bin, time zones, CA
      # certificates (to ask GitHub whether a repository is private), a user,
      # and a font that stands in for the standard PDF fonts (Helvetica,
      # Times, Courier) when a PDF does not embed them.
      packages = each (pkgs: {
        runtime =
          let
            bin = pkgs.buildEnv {
              name = "myacademia-bin";
              paths = tools pkgs ++ [ pkgs.busybox ];
              pathsToLink = [ "/bin" ];
            };
            fonts = pkgs.makeFontsConf { fontDirectories = [ pkgs.liberation_ttf ]; };
          in
          pkgs.runCommand "myacademia-runtime" { } ''
            mkdir -p $out/usr/share $out/etc/fonts $out/etc/ssl/certs
            ln -s ${bin}/bin $out/usr/bin
            ln -s usr/bin $out/bin
            ln -s ${pkgs.tzdata}/share/zoneinfo $out/usr/share/zoneinfo
            ln -s ${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt $out/etc/ssl/certs/ca-certificates.crt
            ln -s ${fonts} $out/etc/fonts/fonts.conf
            # The standard aliases, so Helvetica maps to a font with its metrics.
            ln -s ${pkgs.fontconfig.out}/etc/fonts/conf.d $out/etc/fonts/conf.d
            echo 'academia:x:10001:10001::/data:/bin/false' > $out/etc/passwd
            echo 'academia:x:10001:' > $out/etc/group
          '';
      });
    };
}
