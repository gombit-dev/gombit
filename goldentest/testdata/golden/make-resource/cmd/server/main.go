package main

import (
	"context"
	"log"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/framework"
	"github.com/gombit-dev/gombit/migrations"

	"github.com/example/demo/internal/book"
	"github.com/example/demo/internal/platform"
	"github.com/example/demo/internal/product"
	"github.com/example/demo/internal/web"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	db, err := platform.OpenDatabase(cfg.Database)
	if err != nil {
		log.Fatal(err)
	}

	app, err := framework.New(
		framework.WithConfig(cfg),
		framework.WithDatabase(db),
		framework.WithEmbeddedFrontend(web.FS()),
	)
	if err != nil {
		_ = db.Close()
		log.Fatal(err)
	}

	app.OnStart(func(ctx context.Context) error {
		// Creates the tables only while the app has no migrations. With them,
		// gombit db migrate does.
		return migrations.AutoMigrate(ctx, db, migrations.DefaultDir, app.Logger(), platform.AutoMigrate)
	})
	app.OnStop(func(context.Context) error {
		return db.Close()
	})

	product.Register(app)
	book.Register(app)

	if err := framework.Run(app); err != nil {
		log.Fatal(err)
	}
}
