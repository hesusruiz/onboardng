package mainapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	"github.com/fsnotify/fsnotify"
	passkeys "github.com/hesusruiz/authgo"
	"github.com/hesusruiz/onboardng/credissuance"
	"github.com/hesusruiz/onboardng/internal/configuration"
	"github.com/hesusruiz/onboardng/internal/db"
	"github.com/hesusruiz/onboardng/internal/mail"
	"github.com/hesusruiz/onboardng/internal/maintenance"
	"github.com/hesusruiz/onboardng/internal/server"
	"github.com/hesusruiz/utils/errl"
	"gopkg.in/yaml.v3"
)

// Run is the main entry point for the application
// It defines the commands that can be run:
// - serve: run the server and serve the frontend
// - generate: generate the frontend of the application
// - seal: seal (encrypt) the application config file
func Run() error {

	// Define the main serve command
	serveCmd := flag.NewFlagSet("serve", flag.ExitOnError)
	serveCfgPath := serveCmd.String("config", "", "Path to config file (.yaml or .age)")
	watchFlag := serveCmd.Bool("watch", false, "watch for changes and start server")
	envFlag := serveCmd.String("env", "dev", "environment to serve (dev, pre or pro)")
	port := serveCmd.String("port", "7777", "port for the server")
	noAuth := serveCmd.Bool("noauth", false, "disable authentication, ONLY for testing")

	// Define the generate command
	generateCmd := flag.NewFlagSet("generate", flag.ExitOnError)
	genCfgPath := generateCmd.String("config", "", "Path to config file (.yaml or .age)")
	genEnvFlag := generateCmd.String("env", "dev", "environment to use (dev, pre or pro)")

	// Define the seal command
	sealCmd := flag.NewFlagSet("seal", flag.ExitOnError)
	sealIn := sealCmd.String("in", "", "Plaintext YAML file to encrypt")
	sealOut := sealCmd.String("out", "", "Target encrypted file path")
	sealEnv := sealCmd.String("env", "dev", "environment to seal (dev, pre or pro)")
	newKey := sealCmd.Bool("newkey", false, "Generate a new key to use for encryption")

	// Define the user command to create invitations
	userCmd := flag.NewFlagSet("user", flag.ExitOnError)
	userEmail := userCmd.String("email", "", "Email of the user to invite")
	userDomain := userCmd.String("domain", "", "Full URL of the application")
	userActions := userCmd.String("actions", "read", "Actions that the user can perform: 'read,write,admin'")

	command := os.Getenv("ONBOARDNG_COMMAND")
	var cmdArgs []string

	if command != "" {
		// If command is from ENV, all CLI args are potential flags for that command
		if len(os.Args) > 1 {
			cmdArgs = os.Args[1:]
		}
	} else {
		// If no ENV command, use CLI arg as command
		if len(os.Args) < 2 {
			usage(serveCmd, generateCmd, sealCmd, userCmd)
			return nil
		}
		command = os.Args[1]
		if len(os.Args) > 2 {
			cmdArgs = os.Args[2:]
		}
	}

	// Route the Command
	switch command {
	case "serve":
		// Start the server
		serveCmd.Parse(cmdArgs)

		// Environment variables take precedence over command-line flags
		if envConfig := os.Getenv("ONBOARDNG_CONFIG"); envConfig != "" {
			*serveCfgPath = envConfig
		}
		if envWatch := os.Getenv("ONBOARDNG_WATCH"); envWatch != "" {
			*watchFlag = (envWatch == "true" || envWatch == "1")
		}
		if runtimeEnv := os.Getenv("ONBOARDNG_ENV"); runtimeEnv != "" {
			*envFlag = runtimeEnv
		}
		if envPort := os.Getenv("ONBOARDNG_PORT"); envPort != "" {
			*port = envPort
		}
		if envNoAuth := os.Getenv("ONBOARDNG_NOAUTH"); envNoAuth != "" {
			*noAuth = (envNoAuth == "true" || envNoAuth == "1")
		}

		// Set the logging level to DEBUG if environment is development
		// And also if the environment variable is set
		logLevel := slog.LevelInfo
		if *envFlag == "dev" {
			logLevel = slog.LevelDebug
		}
		if lvl := os.Getenv("ONBOARDNG_LOG"); strings.ToUpper(lvl) != "DEBUG" {
			logLevel = slog.LevelDebug
		}
		slog.SetLogLoggerLevel(logLevel)
		slog.Info("Logging level set:", "level", logLevel)

		// Read and immediately UNSET the secret key from the environment
		secretKey := os.Getenv("AGE_SECRET_KEY")
		if secretKey != "" {
			os.Unsetenv("AGE_SECRET_KEY")
			slog.Info("AGE_SECRET_KEY retrieved and removed from environment")
		}

		// Read secret key from file if not already set by env var
		if secretKey == "" {
			// Try reading from config/age_secret_key.txt
			if data, err := os.ReadFile("config/age_secret_key.txt"); err == nil {
				secretKey = strings.TrimSpace(string(data))
			}
		}

		configPath := resolveConfigPath(*serveCfgPath, *envFlag)
		cfg := LoadEncryptedConfig(configPath, secretKey)
		cfg.Features.DisableAuth = *noAuth

		return serve(cfg, *envFlag, *port, *watchFlag, secretKey)

	case "generate":
		// Generate the frontend
		generateCmd.Parse(cmdArgs)

		if envConfig := os.Getenv("ONBOARDNG_CONFIG"); envConfig != "" {
			*genCfgPath = envConfig
		}
		if runtimeEnv := os.Getenv("ONBOARDNG_ENV"); runtimeEnv != "" {
			*genEnvFlag = runtimeEnv
		}

		// Read and immediately UNSET the secret key from the environment
		secretKey := os.Getenv("AGE_SECRET_KEY")
		if secretKey != "" {
			os.Unsetenv("AGE_SECRET_KEY")
		}

		// Read secret key from file if not already set by env var
		if secretKey == "" {
			// Try reading from config/age_secret_key.txt
			if data, err := os.ReadFile("config/age_secret_key.txt"); err == nil {
				secretKey = strings.TrimSpace(string(data))
			}
		}

		configPath := resolveConfigPath(*genCfgPath, *genEnvFlag)
		cfg := LoadEncryptedConfig(configPath, secretKey)
		return generate(cfg)

	case "seal":
		// Seal the config file
		sealCmd.Parse(cmdArgs)

		if envConfig := os.Getenv("ONBOARDNG_CONFIG"); envConfig != "" && *sealIn == "" {
			*sealIn = envConfig
		}
		if runtimeEnv := os.Getenv("ONBOARDNG_ENV"); runtimeEnv != "" {
			*sealEnv = runtimeEnv
		}

		if *sealIn == "" {
			*sealIn = filepath.Join("config", fmt.Sprintf("config.%s.yaml", *sealEnv))
		}
		if *sealOut == "" {
			*sealOut = fmt.Sprintf("config.%s.age", *sealEnv)
		}

		if err := sealConfig(*sealIn, *sealOut, *newKey); err != nil {
			log.Fatalf("Error sealing config: %v", err)
		}

	case "user":
		// Create a user
		userCmd.Parse(cmdArgs)

		if *userEmail == "" {
			log.Fatalf("Error: email is required")
		}
		if *userDomain == "" {
			log.Fatalf("Error: domain is required")
		}
		if *userActions == "" {
			log.Fatalf("Error: actions is required")
		}

		urlOrigin, err := url.Parse(*userDomain)
		if err != nil {
			return errl.Errorf("Failed to parse allowed origins: %w", err)
		}
		fmt.Println("urlOrigin: ", urlOrigin.Hostname())

		actionArray := strings.Split(*userActions, ",")

		pows := []passkeys.OnePower{
			{
				Type:     "domain",
				Domain:   "onboardng",
				Function: "admin",
				Action:   actionArray,
			},
		}

		pk, err := passkeys.NewPasskeys(passkeys.Config{
			RPDisplayName: "Admin Panel",
			RPID:          urlOrigin.Hostname(),
			RPOrigins:     []string{*userDomain},
			PathPrefix:    "/passkeys",
			HomePage:      "/admin/index",
		})
		if err != nil {
			return errl.Errorf("Failed to initialize Passkeys: %w", err)
		}

		token, err := pk.InviteUserPowers(*userEmail, pows)
		if err != nil {
			return errl.Errorf("Failed to invite user: %w", err)
		}
		fmt.Println("Invite token: ", token)

	default:
		// Show usage
		usage(serveCmd, generateCmd, sealCmd, userCmd)
	}

	return nil

}

func usage(runCmd, generateCmd, sealCmd, userCmd *flag.FlagSet) {
	fmt.Printf("Usage: %s <command> [options]\n\n", filepath.Base(os.Args[0]))

	fmt.Println("Commands:")

	fmt.Println("serve       Run the server")
	runCmd.PrintDefaults()
	fmt.Println()

	fmt.Println("generate  Generate the frontend")
	generateCmd.PrintDefaults()
	fmt.Println()

	fmt.Println("seal      Seal the config file")
	sealCmd.PrintDefaults()
	fmt.Println()

	fmt.Println("user      Invite a user")
	userCmd.PrintDefaults()
	fmt.Println()

}

// resolveConfigPath resolves the configuration file path based on provided path and environment.
func resolveConfigPath(configPath string, env string) string {
	if configPath != "" {
		return configPath
	}
	// Check for environment encrypted config (e.g. config.dev.age)
	envAge := fmt.Sprintf("config.%s.age", env)
	if _, err := os.Stat(envAge); err == nil {
		return envAge
	}
	// Check for environment plaintext YAML (e.g. config/config.dev.yaml)
	envYaml := filepath.Join("config", fmt.Sprintf("config.%s.yaml", env))
	if _, err := os.Stat(envYaml); err == nil {
		return envYaml
	}
	// Check for general config.age
	if _, err := os.Stat("config.age"); err == nil {
		return "config.age"
	}
	// Default to environment-specific yaml path
	return envYaml
}

func serve(cfg configuration.EnvConfig, envFlag string, port string, watchFlag bool, secretKey string) error {

	slog.Info("Starting server", "env", envFlag, "port", port, "watch", watchFlag)

	cfg.Runtime = configuration.RuntimeEnv(envFlag)
	cfg.AgeSecretKey = secretKey
	cfg.Mail.AgeSecretKey = secretKey

	// Override the App URL if set in environment variables
	originsEnv := os.Getenv("AUTH_ORIGINS")
	if originsEnv != "" {
		allowedOrigins := strings.Split(originsEnv, ",")
		cfg.AppURL = allowedOrigins[0]
	}

	fmt.Println(cfg.String())

	// Setup issuer
	issuanceService, err := credissuance.NewLEARIssuance(cfg)
	if err != nil {
		slog.Error("Error creating issuance service", "error", errl.Error(err))
		os.Exit(1)
	}

	// Initialize Database service
	dbService, err := db.NewDBService(cfg.Runtime, "data/onboarding.db")
	if err != nil {
		slog.Error("Error initializing database service", "error", errl.Error(err))
		return err
	}
	defer dbService.Close()

	// Initialize Mail service
	mailService, err := mail.NewMailService(cfg.Runtime, cfg.Mail)
	if err != nil {
		slog.Error("Error initializing mail service", "error", errl.Error(err))
		return err
	}

	adminUser := os.Getenv("ADMIN_USER")
	if adminUser == "" {
		if !cfg.Runtime.IsProduction() {
			adminUser = "admin"
		} else {
			log.Fatalf("Error: ADMIN_USER environment variable is not set")
		}
	}
	adminPassword := os.Getenv("ADMIN_PASSWORD")
	if adminPassword == "" {
		if !cfg.Runtime.IsProduction() {
			adminPassword = "pepe"
		} else {
			log.Fatalf("Error: ADMIN_PASSWORD environment variable is not set")
		}
	}

	serverConfig := &server.ServerConfig{
		Runtime:        cfg.Runtime,
		AppURL:         cfg.AppURL,
		DB:             dbService,
		Marketplace:    cfg.Marketplace.URL,
		Issuer:         issuanceService,
		WalletURL:      cfg.Wallet.CredentialIssuanceCallback,
		Mail:           mailService,
		StaticFilesDir: cfg.DestDir,
		AdminUser:      adminUser,
		AdminPassword:  adminPassword,
		Features:       cfg.Features,
	}

	srv, err := server.NewHTTPServer(serverConfig)
	if err != nil {
		log.Fatalf("Error: Could not create server: %v", err)
	}

	// Initialize and start automated Maintenance service
	maintenanceService := maintenance.NewMaintenanceService()

	// Schedule database maintenance everyday at 03:00
	maintenanceService.AddTask("Database Maintenance", maintenance.Schedule{Hour: 3, Minute: 0}, dbService.RunMaintenance)

	// Run the database maintenance once at startup
	if err := dbService.RunMaintenance(context.Background()); err != nil {
		slog.Error("Startup database maintenance failed", "error", errl.Error(err))
	}

	// Schedule reminders for Sellers that do not complete the second step of the onboarding process
	maintenanceService.AddTask("Send Reminder Emails", maintenance.Schedule{Weekdays: []time.Weekday{time.Monday}, Hour: 8, Minute: 0}, srv.RemindSellers)

	// Start the maintenance service and run the scheduled tasks in the background
	maintenanceService.Start()

	// Start Watcher if requested
	if watchFlag {
		go startWatcher(cfg)
	}

	// Start Server with graceful shutdown on SIGINT/SIGTERM so deferred dbService.Close() runs cleanly
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpServer := &http.Server{
		Addr:    ":" + port,
		Handler: srv.Handler,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("Server running", "env", envFlag, "dir", cfg.DestDir, "url", cfg.AppURL)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			newerr := errl.Error(err)
			slog.Error("Server failed", "error", newerr)
			return newerr
		}
	case <-ctx.Done():
		slog.Info("Shutting down server gracefully")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			newerr := errl.Error(err)
			slog.Error("Server forced to shutdown", "error", newerr)
			return newerr
		}
	}

	return nil
}

func LoadEncryptedConfig(path string, secretKey string) configuration.EnvConfig {
	var source io.ReadCloser

	// Handle both remote and local files
	if strings.HasPrefix(path, "https://") {
		fmt.Printf("Fetching remote config from %s\n", path)
		resp, err := http.Get(path)
		if err != nil {
			log.Fatalf("Error: Could not fetch remote config: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			log.Fatalf("Error: Remote config returned status %d", resp.StatusCode)
		}
		source = resp.Body
	} else {
		slog.Info("Loading local config", "path", path)
		file, err := os.Open(path)
		if err != nil {
			log.Fatalf("Error: Could not open config file: %v", err)
		}
		source = file
	}
	defer source.Close()

	// Read the entire source into memory to calculate the hash
	configBytes, err := io.ReadAll(source)
	if err != nil {
		log.Fatalf("Error: Could not read config source: %v", err)
	}

	// Calculate and print SHA256 hash
	hash := sha256.Sum256(configBytes)
	fmt.Printf("Config file SHA256: %s\n", hex.EncodeToString(hash[:]))

	var reader io.Reader = bytes.NewReader(configBytes)
	if strings.HasSuffix(path, ".age") {
		// Decryption mode
		if secretKey == "" {
			log.Fatal("Error: AGE_SECRET_KEY environment variable is missing but required for .age files")
		}

		identity, err := age.ParseHybridIdentity(secretKey)
		if err != nil {
			log.Fatalf("Error: Invalid identity key: %v", err)
		}

		ageReader, err := age.Decrypt(reader, identity)
		if err != nil {
			log.Fatalf("Error: Failed to decrypt file: %v", err)
		}
		reader = ageReader
	} else {
		// Standard YAML mode (Development)
		slog.Warn("Running in Development Mode (Unencrypted YAML)")
	}

	// Parse YAML
	var cfg configuration.EnvConfig
	if err := yaml.NewDecoder(reader).Decode(&cfg); err != nil {
		log.Fatalf("Error: Failed to parse YAML: %v", err)
	}

	cfg.AgeSecretKey = secretKey
	cfg.Mail.AgeSecretKey = secretKey

	// Prepare Private Key
	priv, err := decryptInternalCredential(cfg.PrivateKey, cfg.PrivateKeyFile, secretKey)
	if err != nil {
		log.Fatalf("Error preparing private key: %v", err)
	}
	cfg.PrivateKey = priv

	// Prepare Machine Credential
	machine, err := decryptInternalCredential(cfg.MachineCredential, cfg.MachineCredentialFile, secretKey)
	if err != nil {
		log.Fatalf("Error preparing machine credential: %v", err)
	}
	cfg.MachineCredential = machine

	return cfg
}

// decryptInternalCredential handles the logic of either decrypting an embedded credential or reading it from a file.
func decryptInternalCredential(encryptedData, filePath, secretKey string) (string, error) {
	if encryptedData != "" {
		if secretKey == "" {
			return "", errl.Errorf("secret key is missing but required for decryption")
		}
		identity, err := age.ParseHybridIdentity(secretKey)
		if err != nil {
			return "", errl.Errorf("invalid identity key: %w", err)
		}
		ageReader, err := age.Decrypt(strings.NewReader(encryptedData), identity)
		if err != nil {
			return "", errl.Errorf("failed to decrypt: %w", err)
		}
		buf, err := io.ReadAll(ageReader)
		if err != nil {
			return "", errl.Errorf("error reading decrypted data: %w", err)
		}
		return string(buf), nil
	}

	if filePath != "" {
		buf, err := os.ReadFile(filePath)
		if err != nil {
			return "", errl.Errorf("error reading from file %s: %w", filePath, err)
		}
		return string(buf), nil
	}

	return "", nil
}

// sealConfig encrypts a plain config file using age encryption
// It also encrypts the private key and machine credential, reading from the file paths specified in the config.
// The encrypted private key and machine credential are stored in the corresponding fields in the config.
func sealConfig(inputPath, outputPath string, newKey bool) error {
	// Load plain unencrypted config file
	plainBytes, err := os.ReadFile(inputPath)
	if err != nil {
		return err
	}

	// Parse YAML
	var cfg configuration.EnvConfig
	if err := yaml.NewDecoder(bytes.NewReader(plainBytes)).Decode(&cfg); err != nil {
		return err
	}

	// If newKey is true, generate a new key
	// Otherwise, use the one in the config/age_secret_key.txt file
	var identity *age.HybridIdentity
	var publicKey age.Recipient
	var secretKeyPath string
	if newKey {

		// Generate new identity (Private + Public)
		identity, err = age.GenerateHybridIdentity()
		if err != nil {
			log.Fatalf("Error: Key generation failed: %v", err)
		}
		publicKey = identity.Recipient()

		// Save the private key to a file in the config/ directory
		// This directory is ignored by git
		secretKeyPath = filepath.Join("config", "age_secret_key.txt")
		if err := os.WriteFile(secretKeyPath, []byte(identity.String()), 0600); err != nil {
			return errl.Errorf("failed to save private key to %s: %w", secretKeyPath, err)
		}
	} else {
		// Read the public key from the existing secret key file
		secretKeyPath = filepath.Join("config", "age_secret_key.txt")
		secretKeyBytes, err := os.ReadFile(secretKeyPath)
		if err != nil {
			return errl.Errorf("failed to read private key from %s: %w", secretKeyPath, err)
		}
		identity, err = age.ParseHybridIdentity(string(secretKeyBytes))
		if err != nil {
			return errl.Errorf("failed to parse private key from %s: %w", secretKeyPath, err)
		}
		publicKey = identity.Recipient()
	} // End of if newKey

	// Encrypt private key and machine credential
	// Encrypt also the SMTP password
	if cfg.PrivateKeyFile != "" {
		privateKeyEncrypted, err := sealFile(cfg.PrivateKeyFile, publicKey)
		if err != nil {
			return err
		}
		cfg.PrivateKey = string(privateKeyEncrypted)
	}
	if cfg.MachineCredentialFile != "" {
		machineCredentialEncrypted, err := sealFile(cfg.MachineCredentialFile, publicKey)
		if err != nil {
			return err
		}
		cfg.MachineCredential = string(machineCredentialEncrypted)
	}
	if cfg.Mail.SMTP.PasswordFile != "" {
		smtpPasswordEncrypted, err := sealFile(cfg.Mail.SMTP.PasswordFile, publicKey)
		if err != nil {
			return err
		}
		cfg.Mail.SMTP.Password = string(smtpPasswordEncrypted)
	}

	// Marshall to YAML
	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	ageWriter, err := age.Encrypt(&buf, publicKey)
	if err != nil {
		return err
	}
	if _, err := ageWriter.Write(yamlBytes); err != nil {
		return err
	}
	ageWriter.Close()

	// Write config file
	if err := os.WriteFile(outputPath, buf.Bytes(), 0600); err != nil {
		return err
	}

	// Print a different message depending on whether the key was generated or read
	if newKey {

		// Present the credentials to the user
		fmt.Println("=======================================================================")
		fmt.Println("✅ CONFIGURATION SEALED WITH POST-QUANTUM ENCRYPTION (MLKEM768-X25519)")
		fmt.Println("=======================================================================")
		fmt.Printf("Encrypted File: %s\n", outputPath)
		fmt.Printf("Private Key:    %s\n", identity.String())
		fmt.Printf("Key saved in:   %s (GIT-IGNORED)\n", secretKeyPath)
		fmt.Println("=======================================================================")
		fmt.Println("ACTION REQUIRED:")
		fmt.Println("1. Commit the .age file to your repository.")
		fmt.Println("2. Set the Private Key as AGE_SECRET_KEY in your environment.")
		fmt.Printf("   (Or use the saved key in %s)\n", secretKeyPath)
		fmt.Println("3. DO NOT LOSE THIS KEY. It cannot be recovered.")
		fmt.Println("=======================================================================")
	} else {
		// Present the credentials to the user
		fmt.Println("=======================================================================")
		fmt.Println("✅ CONFIGURATION SEALED WITH POST-QUANTUM ENCRYPTION (MLKEM768-X25519)")
		fmt.Println("=======================================================================")
		fmt.Printf("Encrypted File: %s\n", outputPath)
		fmt.Printf("Private Key:    %s\n", identity.String())
		fmt.Printf("Key read from:  %s\n", secretKeyPath)
		fmt.Println("=======================================================================")
		fmt.Println("ACTION REQUIRED:")
		fmt.Println("1. Commit the .age file to your repository.")
		fmt.Println("2. Set the Private Key as AGE_SECRET_KEY in your environment.")
		fmt.Println("3. DO NOT LOSE THIS KEY. It cannot be recovered.")
		fmt.Println("=======================================================================")
	}

	return nil
}

// sealFile encrypts a file using age encryption
// It returns the encrypted file as a byte array
func sealFile(inputPath string, publicKey age.Recipient) ([]byte, error) {
	inputFile, err := os.Open(inputPath)
	if err != nil {
		return nil, err
	}
	defer inputFile.Close()

	var buf bytes.Buffer
	ageWriter, err := age.Encrypt(&buf, publicKey)
	if err != nil {
		return nil, err
	}

	if _, err := io.Copy(ageWriter, inputFile); err != nil {
		return nil, err
	}
	if err := ageWriter.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// startWatcher is a development/debugging feature that rebuilds the frontend when the frontend source code changes.
// It should not be used in production
func startWatcher(cfg configuration.EnvConfig) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		slog.Error("❌ Watcher Error", "error", err)
		return
	}
	defer watcher.Close()

	// We are going to watch the src directory and its subdirectories for changes
	// If you have some other directories you want to watch, add them to watchPaths
	watchPaths := []string{
		cfg.SrcDir,
	}

	for _, path := range watchPaths {
		err = filepath.Walk(path, func(walkPath string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return watcher.Add(walkPath)
			}
			return nil
		})
		if err != nil {
			slog.Warn("⚠️ Error walking path", "path", path, "error", err)
		}
	}

	slog.Info("👀 Watching for changes...")

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			// We only care about events that modify files in the src directory
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 &&
				strings.HasPrefix(event.Name, cfg.SrcDir) {
				slog.Info("📝 File updated. Regenerating...", "file", event.Name)
				generate(cfg)
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			slog.Error("❌ Watcher error", "error", err)
		}
	}
}
