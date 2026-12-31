GOOS=linux GOARCH=amd64 CGO_ENABLED=1 \
  CC="zig cc -target x86_64-linux-gnu" \
  CXX="zig c++ -target x86_64-linux-gnu" \
  go build -gcflags="all=-N -l"
