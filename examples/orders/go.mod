module example.com/orders

go 1.21

require github.com/dzlzh/logx v0.0.0

require (
	go.uber.org/multierr v1.10.0 // indirect
	go.uber.org/zap v1.28.0 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
)

replace github.com/dzlzh/logx => ../..
