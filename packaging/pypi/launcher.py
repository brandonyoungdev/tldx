import os
import subprocess
import sys


def main():
    name = "tldx.exe" if os.name == "nt" else "tldx"
    binary = os.path.join(os.path.dirname(os.path.abspath(__file__)), "bin", name)
    args = [binary, *sys.argv[1:]]

    if os.name != "nt":
        os.execv(binary, args)

    with subprocess.Popen(args) as child:
        while True:
            try:
                sys.exit(child.wait())
            except KeyboardInterrupt:
                continue


if __name__ == "__main__":
    main()
