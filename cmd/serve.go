package cmd

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"net/rpc"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/handlers"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/repositories"
	"github.com/energiegedrag-nl/needforheat-server-api/services"
	"github.com/energiegedrag-nl/needforheat-server-api/swaggerdocs"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

func init() {
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the needforheat API server",
		RunE:  handleServe,
	}

	rootCmd.AddCommand(serveCmd)
}

const (
	shutdownTimeout    = 30 * time.Second
	preRenewalDuration = 12 * time.Hour
)

func handleServe(cmd *cobra.Command, args []string) error {
	config := getConfiguration()

	logrus.SetFormatter(&logrus.TextFormatter{
		DisableColors: false,
		FullTimestamp: true,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	dbCtx, dbCancel := context.WithTimeout(ctx, 10*time.Second)
	defer dbCancel()

	db, err := repositories.NewDatabaseConnectionAndMigrate(dbCtx, config.DatabaseDSN)

	if err != nil {
		logrus.Fatal(err)
	}

	//Important services for admin and auth
	authService, err := services.NewAuthorizationServiceFromFiles("./data/key.pem", "./data/token.key")
	if err != nil {
		logrus.Fatal(err)
	}
	authService.UseLegacyTokens(config.LegacyTokens, repositories.NewLegacyTokenRepository(db))
	logrus.Info("tokens with an old signature (ES256): ", config.LegacyTokens)
	authHandler := handlers.NewAuthorizationHandler(authService)

	adminRepository, err := repositories.NewAdminRepository("./data/admins.db")
	if err != nil {
		logrus.Fatal(err)
	}
	adminService := services.NewAdminService(adminRepository, authService)
	adminHandler := handlers.NewAdminHandler(adminService)

	adminAuth := authHandler.Middleware(authorization.AdminToken)
	accountAuth := authHandler.Middleware(authorization.AccountToken)
	deviceORaccountAuth := authHandler.DoubleMiddleware(authorization.DeviceToken, authorization.AccountToken)
	deviceAuth := authHandler.Middleware(authorization.DeviceToken)

	//Repositories
	appRepository := repositories.NewAppRepository(db)
	cloudFeedTypeRepository := repositories.NewCloudFeedTypeRepository(db)
	cloudFeedRepository := repositories.NewCloudFeedRepository(db)
	campaignRepository := repositories.NewCampaignRepository(db)
	propertyRepository := repositories.NewPropertyRepository(db)
	uploadRepository := repositories.NewUploadRepository(db)
	accountRepository := repositories.NewAccountRepository(db)
	authHandler.CheckAccountTokens(accountRepository)
	deviceTypeRepository := repositories.NewDeviceTypeRepository(db)
	deviceRepository := repositories.NewDeviceRepository(db)
	dataSourceListRepository := repositories.NewDataSourceListRepository(db)
	dataSourceTypeRepository := repositories.NewDataSourceTypeRepository(db)
	energyQueryRepository := repositories.NewEnergyQueryRepository(db)
	energyQueryTypeRepository := repositories.NewEnergyQueryTypeRepository(db)
	apiKeyRepository := repositories.NewAPIKeyRepository(db)

	//Services
	appService := services.NewAppService(appRepository)
	cloudFeedTypeService := services.NewCloudFeedTypeService(cloudFeedTypeRepository)
	propertyService := services.NewPropertyService(propertyRepository)
	deviceTypeService := services.NewDeviceTypeService(deviceTypeRepository, propertyService)
	energyQueryTypeService := services.NewEnergyQueryTypeService(energyQueryTypeRepository, propertyService)
	dataSourceTypeService := services.NewDataSourceTypeService(
		dataSourceTypeRepository,
		deviceTypeService,
		cloudFeedTypeService,
		energyQueryTypeService,
	)
	dataSourceListService := services.NewDataSourceListService(dataSourceListRepository, dataSourceTypeService)
	campaignService := services.NewCampaignService(campaignRepository, appService, dataSourceListService)
	uploadService := services.NewUploadService(uploadRepository, deviceRepository, propertyService)
	cloudFeedService := services.NewCloudFeedService(cloudFeedRepository, cloudFeedTypeRepository, uploadService)
	accountService := services.NewAccountService(accountRepository, authService, appService, campaignService, cloudFeedService, dataSourceTypeService)
	accountService.UseInvitationCodes(config.InvitationCodes)
	energyQueryService := services.NewEnergyQueryService(energyQueryRepository, authService, energyQueryTypeService, accountService, uploadService)
	deviceService := services.NewDeviceService(deviceRepository, authService, deviceTypeService, accountService, uploadService)
	apiKeyService := services.NewAPIKeyService(apiKeyRepository)

	//Handlers
	appHandler := handlers.NewAppHandler(appService)
	cloudFeedTypeHandler := handlers.NewCloudFeedTypeHandler(cloudFeedTypeService)
	cloudFeedHandler := handlers.NewCloudFeedHandler(cloudFeedService)
	campaignHandler := handlers.NewCampaignHandler(campaignService)
	uploadHandler := handlers.NewUploadHandler(uploadService, config.Location, authService.HomeKey)
	accountHandler := handlers.NewAccountHandler(accountService)
	deviceTypeHandler := handlers.NewDeviceTypeHandler(deviceTypeService)
	deviceHandler := handlers.NewDeviceHandler(deviceService)
	dataSourceListHandler := handlers.NewDataSourceListHandler(dataSourceListService)
	dataSourceTypeHandler := handlers.NewDataSourceTypeHandler(dataSourceTypeService)
	energyQueryHandler := handlers.NewEnergyQueryHandler(energyQueryService)
	energyQueryTypeHandler := handlers.NewEnergyQueryTypeHandler(energyQueryTypeService)
	apiKeyHandler := handlers.NewAPIKeyHandler(apiKeyService)
	cockpitHandler := handlers.NewCockpitHandler(repositories.NewCockpitRepository(db), accountService)
	inventoryHandler := handlers.NewInventoryHandler(repositories.NewInventoryRepository(db))
	vaultHandler := handlers.NewVaultHandler(repositories.NewVaultRepository(db))
	propertyLabelHandler := handlers.NewPropertyLabelHandler(repositories.NewPropertyLabelRepository(db), accountService)

	go cloudFeedService.RefreshTokensInBackground(ctx, preRenewalDuration)
	go cloudFeedService.DownloadInBackground(ctx, config.downloadStartTime)

	//Router
	newRouter := func() *chi.Mux {
		r := chi.NewRouter()
		r.Use(middleware.Timeout(time.Second * 30))
		r.Use(middleware.Heartbeat("/healthcheck")) // Endpoint for health check.
		r.Use(middleware.RequestLogger(&middleware.DefaultLogFormatter{Logger: logrus.StandardLogger()}))
		return r
	}
	r := newRouter()

	r.Route("/account", func(r chi.Router) {
		// Both check the invitation in the Authorization header themselves: a short code or a JWT.
		r.Method("POST", "/activate", handlers.Handler(accountHandler.Activate))    // POST on /account/activate.
		r.Method("GET", "/invitation", handlers.Handler(accountHandler.Invitation)) // GET on /account/invitation.

		r.Route("/{account_id}", func(r chi.Router) {
			r.Method("GET", "/", accountAuth(accountHandler.GetAccountByID))                     // GET on /account/{account_id}.
			r.Method("POST", "/cloud_feed", accountAuth(cloudFeedHandler.Create))                // POST on /account/{account_id}/cloud_feed_auth.
			r.Method("GET", "/cloud_feed", accountAuth(accountHandler.GetCloudFeedAuthStatuses)) // GET on /account/{account_id}/cloud_feed_auth.
		})
	})

	r.Route("/device", func(r chi.Router) {
		r.Method("POST", "/", accountAuth(deviceHandler.Create))                                         // POST on /device.
		r.Method("POST", "/activate", handlers.Handler(deviceHandler.Activate))                          // POST on /device/activate.
		r.Method("POST", "/info", deviceAuth(deviceHandler.Info))                                        // POST on /device/info.
		r.Method("GET", "/{device_name}", accountAuth(deviceHandler.GetDeviceByName))                    // GET on /device/{device_name}.
		r.Method("PUT", "/{device_name}/room", accountAuth(deviceHandler.SetRoom))                       // PUT on /device/{device_name}/room.
		r.Method("PUT", "/{device_name}/own_name", accountAuth(deviceHandler.SetOwnName))                // PUT on /device/{device_name}/own_name.
		r.Method("GET", "/all", accountAuth(deviceHandler.GetDevicesByAccount))                          // GET on /device/all.
		r.Method("GET", "/{device_name}/measurements", accountAuth(deviceHandler.GetDeviceMeasurements)) // GET on /device/{device_name}/measurements.
		r.Method("GET", "/{device_name}/properties", accountAuth(deviceHandler.GetDeviceProperties))     // GET on /device/{device_name}/properties.
	})

	r.Method("POST", "/upload", deviceORaccountAuth(uploadHandler.Create)) // POST on /upload.

	r.Route("/energy_query", func(r chi.Router) {
		r.Method("POST", "/", accountAuth(energyQueryHandler.Create))                                                    // POST on /energy_query.
		r.Method("GET", "/{energy_query_type}", accountAuth(energyQueryHandler.GetEnergyQueryByName))                    // GET on /energy_query/{energy_query_type}.
		r.Method("GET", "/all", accountAuth(energyQueryHandler.GetEnergyQueriesByAccount))                               // GET on /energy_query/all.
		r.Method("GET", "/{energy_query_type}/measurements", accountAuth(energyQueryHandler.GetEnergyQueryMeasurements)) // GET on /energy_query/{energy_query_type}/measurements.
		r.Method("GET", "/{energy_query_type}/properties", accountAuth(energyQueryHandler.GetEnergyQueryProperties))     // GET on /energy_query/{energy_query_type}/properties.
	})

	r.Method("GET", "/api_key/{api_name}", accountAuth(apiKeyHandler.GetAPIKey)) // GET on /api_key/{api_name}

	r.Method("GET", "/property_labels", accountAuth(propertyLabelHandler.ForAccount)) // GET on /property_labels?language=nl-NL

	// Every route that needs an admin token is served on a separate listener (NFH_ADMIN_ADDR), not on the public one:
	// whatever the reverse proxy does with the public port, these routes are not on it. Only the Cockpit (on the
	// server's Docker network, itself reachable from WireGuard or the LAN only) should reach the admin port.
	// All of them check the admin's expiry and revocation (adminHandler.Middleware); /data_source_list and
	// /data_source_type did not before.
	admin := func(h handlers.Handler) handlers.Handler { return adminAuth(adminHandler.Middleware(h)) }
	adminRouter := newRouter()
	adminRouter.Method("POST", "/app", admin(appHandler.Create))
	adminRouter.Method("POST", "/cloud_feed_type", admin(cloudFeedTypeHandler.Create))
	adminRouter.Method("POST", "/campaign", admin(campaignHandler.Create))
	adminRouter.Method("POST", "/account", admin(accountHandler.Create))
	adminRouter.Method("POST", "/device_type", admin(deviceTypeHandler.Create))
	adminRouter.Method("POST", "/data_source_list", admin(dataSourceListHandler.Create))
	adminRouter.Method("POST", "/data_source_type", admin(dataSourceTypeHandler.Create))
	adminRouter.Method("POST", "/energy_query_type", admin(energyQueryTypeHandler.Create))
	adminRouter.Method("PUT", "/property_labels", admin(propertyLabelHandler.Set))
	// Routes for the NeedForHeat Cockpit (energiegedrag-cockpit docs/ontwerp.md).
	adminRouter.Route("/admin", func(r chi.Router) {
		r.Method("GET", "/overview", admin(cockpitHandler.Overview))
		r.Method("GET", "/campaigns/{campaign_id}/status", admin(cockpitHandler.CampaignStatus))
		r.Method("PATCH", "/campaigns/{campaign_id}", admin(cockpitHandler.UpdateCampaign))
		r.Method("POST", "/campaigns/{campaign_id}/accounts", admin(cockpitHandler.CreateAccounts))
		r.Method("POST", "/accounts/{account_id}/invitation", admin(cockpitHandler.NewInvitation))
		// Device inventory of the flash station.
		r.Method("GET", "/inventory", admin(inventoryHandler.List))
		r.Method("POST", "/inventory/flash", admin(inventoryHandler.RecordFlash))
		r.Method("GET", "/inventory/mac/{mac}", admin(inventoryHandler.GetByMAC))
		r.Method("GET", "/inventory/{device_id}", admin(inventoryHandler.Get))
		r.Method("POST", "/inventory/{device_id}/events", admin(inventoryHandler.Apply))
		// Release a device for another participant (TODO reuse), also when it is not in the inventory.
		r.Method("POST", "/devices/{device_name}/release", admin(inventoryHandler.ReleaseDevice))
		// Local vault (energiegedrag-cockpit docs/kluis.md): stored encrypted, the server cannot read it. Mail setting per campaign.
		r.Method("GET", "/vaults/{vault_id}", admin(vaultHandler.Get))
		r.Method("PUT", "/vaults/{vault_id}", admin(vaultHandler.Put))
		r.Method("GET", "/vaults/{vault_id}/versions", admin(vaultHandler.Versions))
		r.Method("GET", "/vaults/{vault_id}/versions/{version}", admin(vaultHandler.GetVersion))
		r.Method("GET", "/campaigns/{campaign_id}/mail", admin(vaultHandler.CampaignMail))
		r.Method("PUT", "/campaigns/{campaign_id}/mail", admin(vaultHandler.SetCampaignMail))
	})

	setupSwaggerDocs(r, config.BaseURL)

	go setupRPCHandler(adminHandler, cloudFeedHandler)

	server := &http.Server{
		Addr:              ":8080",
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second, // Protects against slowloris (gosec G112).
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	servers := []*http.Server{server}
	if config.AdminAddr != "" {
		servers = append(servers, &http.Server{
			Addr:              config.AdminAddr,
			Handler:           adminRouter,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
		})
	} else {
		logrus.Warning("NFH_ADMIN_ADDR is empty: the admin routes (/admin) are not served")
	}

	err = listenAndServe(ctx, servers...)
	if err != nil {
		return err
	}
	return nil
}

const (
	day                 = time.Hour * 24
	defaultDownloadTime = "04h00s"
	defaultAdminAddr    = ":8082" // 127.0.0.1:8081 is the RPC listener of the admin CLI
	defaultTimezone     = "Europe/Amsterdam"
)

type Configuration struct {
	DatabaseDSN       string
	BaseURL           string
	AdminAddr         string              // Listen address of the admin routes; empty: not served.
	Location          *time.Location      // Time zone whose offset devices get for their screen.
	InvitationCodes   bool                // Put a short code in new invitations instead of a JWT.
	LegacyTokens      services.LegacyMode // Which tokens with an old signature (ES256) are accepted.
	downloadStartTime time.Time
}

func getConfiguration() Configuration {
	dsn, ok := os.LookupEnv("NFH_DSN")
	if !ok {
		logrus.Fatal("NFH_DSN was not set")
	}

	baseURL, ok := os.LookupEnv("NFH_BASE_URL")
	if !ok {
		logrus.Fatal("NFH_BASE_URL was not set")
	}

	downloadTime, ok := os.LookupEnv("NFH_DOWNLOAD_TIME")
	if !ok {
		logrus.Warning("NFH_DOWNLOAD_TIME was not set. defaulting to", defaultDownloadTime)
		downloadTime = defaultDownloadTime
	}

	duration, err := time.ParseDuration(downloadTime)
	if err != nil {
		logrus.Fatal(err)
	}

	downloadStartTime := time.Now().Truncate(day)
	downloadStartTime = downloadStartTime.Add(duration)
	// If time is in the past, add 1 day.
	if downloadStartTime.Before(time.Now()) {
		downloadStartTime = downloadStartTime.Add(day)
	}

	adminAddr, ok := os.LookupEnv("NFH_ADMIN_ADDR")
	if !ok {
		adminAddr = defaultAdminAddr
	}

	timezone, ok := os.LookupEnv("NFH_TIMEZONE")
	if !ok || timezone == "" {
		timezone = defaultTimezone
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		logrus.Fatal("NFH_TIMEZONE: ", err)
	}

	invitationCodes := false
	if value := os.Getenv("NFH_INVITATION_CODES"); value != "" {
		invitationCodes, err = strconv.ParseBool(value)
		if err != nil {
			logrus.Fatal("NFH_INVITATION_CODES: ", err)
		}
	}

	legacyTokens, err := services.ParseLegacyMode(os.Getenv("NFH_LEGACY_TOKENS"))
	if err != nil {
		logrus.Fatal("NFH_LEGACY_TOKENS: ", err)
	}

	return Configuration{
		DatabaseDSN:       dsn,
		BaseURL:           baseURL,
		AdminAddr:         adminAddr,
		Location:          location,
		InvitationCodes:   invitationCodes,
		LegacyTokens:      legacyTokens,
		downloadStartTime: downloadStartTime,
	}
}

func listenAndServe(ctx context.Context, servers ...*http.Server) error {
	g, gCtx := errgroup.WithContext(ctx)

	for _, server := range servers {
		g.Go(func() error {
			err := server.ListenAndServe()
			if err == http.ErrServerClosed {
				return nil
			}
			return err
		})
		logrus.Infoln("listening on", server.Addr)

		g.Go(func() error {
			<-gCtx.Done()

			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()

			return server.Shutdown(shutdownCtx)
		})
	}

	err := g.Wait()
	if err != http.ErrServerClosed {
		return err
	}
	return nil
}

func setupSwaggerDocs(r *chi.Mux, baseURL string) {
	swaggerUI, err := fs.Sub(swaggerdocs.StaticFiles, "swagger-ui")
	if err != nil {
		logrus.Fatal(err)
	}

	docsHandler, err := handlers.NewDocsHandler(swaggerdocs.StaticFiles, baseURL)
	if err != nil {
		logrus.Fatal(err)
	}

	r.Method("GET", "/openapi.yml", handlers.Handler(docsHandler.OpenAPISpec))                        // Serve openapi.yml
	r.Method("GET", "/docs/*", http.StripPrefix("/docs/", http.FileServer(http.FS(swaggerUI))))       // Serve static files.
	r.Method("GET", "/docs", handlers.Handler(docsHandler.RedirectDocs(http.StatusMovedPermanently))) // Redirect /docs to /docs/
	r.Method("GET", "/", handlers.Handler(docsHandler.RedirectDocs(http.StatusSeeOther)))             // Redirect / to /docs/
}

func setupRPCHandler(handlers ...any) {

	for _, handler := range handlers {
		rpc.Register(handler)
	}

	rpc.HandleHTTP()

	listener, err := net.Listen("tcp4", "127.0.0.1:8081")
	if err != nil {
		logrus.Fatal(err)
	}

	err = http.Serve(listener, nil)
	if err != nil {
		logrus.Fatal(err)
	}
}
