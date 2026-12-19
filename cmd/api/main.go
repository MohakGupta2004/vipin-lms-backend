package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/cdn"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/config"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/database"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/email"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/handlers"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/middleware"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/service"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/storage"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	_ "github.com/MohakGupta2004/vipin-lms-backend/docs"
)

const (
	serverShutdownTimeout = 15 * time.Second
)

// @title			Vipin LMS API
// @version		1.0
// @description	Backend API for the Vipin LMS platform.
// @BasePath		/api/v1
func main() {
	cfg := config.MustLoad()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(cfg.DBUrl)
	if err != nil {
		panic(err)
	}

	logHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		AddSource: true,
		Level:     slog.LevelInfo,
	})

	logger := slog.New(logHandler)
	slog.SetDefault(logger)

	fmt.Println("DATABASE CONNECTED")

	// PDF storage is opt-in: without GCS_ENABLE=true no Google client is created and no credentials are needed.
	var pdfStore storage.PDFStore = storage.DisabledPDFStore{}
	if cfg.GCSEnabled {
		pdfStore, err = storage.NewGCSPDFStore(ctx, cfg.GCSBucketName)
		if err != nil {
			panic(err)
		}
		fmt.Println("GCS STORAGE ENABLED, BUCKET:", cfg.GCSBucketName)
	} else {
		fmt.Println("GCS STORAGE DISABLED (set GCS_ENABLE=true to enable PDF uploads)")
	}

	// Video storage follows the same switch. Videos are transcoded in the instructor's browser, so the
	// server only signs upload forms, checks the uploaded HLS files and signs playback URLs.
	var videoStore storage.VideoStore = storage.DisabledVideoStore{}
	var cdnSigner *cdn.Signer
	if cfg.GCSEnabled {
		cdnSigner, err = cdn.NewSigner(cfg.CDNDomain, cfg.CDNKeyName, cfg.CDNSigningKey)
		if err != nil {
			panic(err)
		}
		videoStore, err = storage.NewGCSVideoStore(ctx, cfg.GCSBucketName)
		if err != nil {
			panic(err)
		}
	}

	mux := http.NewServeMux()

	// repositories
	userRepo := models.NewUserRepository(db)
	postRepo := models.NewPostRepository(db)
	courseRepo := models.NewCourseRepository(db)
	examRepo := models.NewExamRepository(db)
	enrollmentRepo := models.NewEnrollmentRepository(db)
	lessonRepo := models.NewLessonRepository(db)
	noteRepo := models.NewNoteRepository(db)
	quizRepo := models.NewQuizRepository(db)
	flashcardRepo := models.NewFlashcardRepository(db)
	videoRepo := models.NewVideoRepository(db)
	learningRepo := models.NewLearningRepository(db)
	otpRepo := models.NewOTPRepository(db)
	studentRepo := models.NewStudentRepository(db)
	siteRepo := models.NewSiteRepository(db)
	siteBatchRepo := models.NewSiteBatchRepository(db)
	siteBannerRepo := models.NewSiteBannerRepository(db)
	adminRepo := models.NewAdminRepository(db)
	diagnosticRepo := models.NewDiagnosticRepository(db)

	// emails are sent by a background worker pool so requests never wait on Resend
	emailQueue := email.NewQueue(email.NewResendSender(cfg.ResendAPIKey, cfg.EmailFrom, cfg.EmailRatePerSecond))
	emailQueue.Start()

	// services
	authService := service.NewAuthService(userRepo, ctx, cfg.JWTSecretKey, cfg.AccessTokenExpiry, cfg.RefreshSecretKey, cfg.RefreshTokenExpiry) // Set the access token expiry duration

	// deleting a course or lesson deletes its videos, so those services start the videos' file cleanup
	videoService := service.NewVideoService(videoRepo, lessonRepo, videoStore, cdnSigner)

	postService := service.NewPostService(postRepo)
	courseService := service.NewCourseService(courseRepo, videoService)
	enrollmentService := service.NewEnrollmentService(enrollmentRepo)
	lessonService := service.NewLessonService(lessonRepo, noteRepo, pdfStore, videoService)
	noteService := service.NewNoteService(noteRepo, lessonRepo, pdfStore)
	quizService := service.NewQuizService(quizRepo, lessonRepo)
	flashcardService := service.NewFlashcardService(flashcardRepo, lessonRepo)
	userService := service.NewUserService(userRepo)
	learningService := service.NewLearningService(learningRepo)
	studentService := service.NewStudentService(studentRepo)
	siteService := service.NewSiteService(siteRepo)
	// batch and banner edits tell the public website to refetch them
	websiteRevalidator := service.NewWebsiteRevalidator(cfg.WebsiteRevalidateURL, cfg.WebsiteRevalidateSecret)
	siteBatchService := service.NewSiteBatchService(siteBatchRepo, websiteRevalidator)
	siteBannerService := service.NewSiteBannerService(siteBannerRepo, websiteRevalidator)
	adminService := service.NewAdminService(adminRepo)
	diagnosticService := service.NewDiagnosticService(diagnosticRepo, emailQueue)

	// removes abandoned video uploads in the background; returns at once when GCS is disabled
	videoMaintenanceDone := make(chan struct{})
	go func() {
		defer close(videoMaintenanceDone)
		videoService.RunMaintenance(ctx)
	}()

	verificationService := service.NewVerificationService(userRepo, otpRepo, emailQueue, authService, cfg.JWTSecretKey)

	// middlewares
	authMiddleware := middleware.NewAuthMiddleware(cfg.JWTSecretKey, authService, userRepo)

	// handlerFunctions
	authHandler := handlers.NewAuthHandler(userRepo, authService, cfg.CrossSiteCookies)
	verificationHandler := handlers.NewVerificationHandler(verificationService)
	postHandler := handlers.NewPostHandler(postService)
	courseHandler := handlers.NewCourseHandler(courseService)
	examHandler := handlers.NewExamHandler(examRepo)
	enrollmentHandler := handlers.NewEnrollmentHandler(enrollmentService)
	lessonHandler := handlers.NewLessonHandler(lessonService)
	noteHandler := handlers.NewNoteHandler(noteService)
	quizHandler := handlers.NewQuizHandler(quizService)
	flashcardHandler := handlers.NewFlashcardHandler(flashcardService)
	userHandler := handlers.NewUserHandler(userService)
	videoHandler := handlers.NewVideoHandler(videoService)
	learningHandler := handlers.NewLearningHandler(learningService)
	studentHandler := handlers.NewStudentHandler(studentService)
	siteHandler := handlers.NewSiteHandler(siteService)
	siteBatchHandler := handlers.NewSiteBatchHandler(siteBatchService)
	siteBannerHandler := handlers.NewSiteBannerHandler(siteBannerService)
	adminHandler := handlers.NewAdminHandler(adminService)
	diagnosticHandler := handlers.NewDiagnosticHandler(diagnosticService)

	// handlers
	mux.HandleFunc("GET /api/v1/healthz", handlers.HealthHandler)
	mux.Handle("GET /swagger/", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))

	// auth routes
	mux.HandleFunc("POST /api/v1/auth/register", authHandler.RegisterHandler)
	mux.HandleFunc("POST /api/v1/auth/login", authHandler.LoginHandler)
	mux.HandleFunc("POST /api/v1/auth/refresh", authHandler.RefreshTokenHandler)
	mux.HandleFunc("POST /api/v1/auth/logout", authHandler.LogoutHandler) // no auth: must work with an expired session
	mux.Handle("GET /api/v1/auth/me", authMiddleware.RequireAuth(http.HandlerFunc(authHandler.MeHandler)))

	// email verification and password reset; each route has its own per-IP limit (requests per 15 minutes)
	limit := func(n int) func(http.Handler) http.Handler {
		return middleware.NewRateLimiter(ctx, n, 15*time.Minute, cfg.TrustProxy).Limit
	}
	mux.Handle("POST /api/v1/auth/verify-email", limit(5)(authMiddleware.RequireAuth(http.HandlerFunc(verificationHandler.SendVerificationEmail))))
	mux.Handle("POST /api/v1/auth/forgot-password", limit(5)(http.HandlerFunc(verificationHandler.ForgotPassword)))
	mux.Handle("POST /api/v1/auth/verify-otp", limit(15)(http.HandlerFunc(verificationHandler.VerifyOTP)))
	mux.Handle("POST /api/v1/auth/reset-password", limit(10)(http.HandlerFunc(verificationHandler.ResetPassword)))

	// user routes (admin only, checked in the service)
	mux.Handle("GET /api/v1/users", authMiddleware.RequireAuth(http.HandlerFunc(userHandler.ListUsers)))
	mux.Handle("GET /api/v1/admin/site/overview", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.GetSiteOverview)))
	mux.Handle("GET /api/v1/admin/site/leads", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.ListSiteLeads)))
	mux.Handle("GET /api/v1/admin/site/leads/emails", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.ListSiteLeadEmails)))
	mux.Handle("GET /api/v1/admin/site/leads/phones", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.ListSiteLeadPhones)))
	mux.Handle("GET /api/v1/admin/site/visitors", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.ListSiteVisitors)))
	mux.Handle("GET /api/v1/admin/site/visitors/{id}/events", authMiddleware.RequireAuth(http.HandlerFunc(siteHandler.ListSiteVisitorEvents)))
	// website group batches: admin edits them; the public website reads the published ones (no auth)
	mux.Handle("GET /api/v1/admin/site/batches", authMiddleware.RequireAuth(http.HandlerFunc(siteBatchHandler.ListSiteBatches)))
	mux.Handle("POST /api/v1/admin/site/batches", authMiddleware.RequireAuth(http.HandlerFunc(siteBatchHandler.CreateSiteBatch)))
	mux.Handle("PUT /api/v1/admin/site/batches/{id}", authMiddleware.RequireAuth(http.HandlerFunc(siteBatchHandler.UpdateSiteBatch)))
	mux.Handle("DELETE /api/v1/admin/site/batches/{id}", authMiddleware.RequireAuth(http.HandlerFunc(siteBatchHandler.DeleteSiteBatch)))
	mux.HandleFunc("GET /api/v1/site/batches", siteBatchHandler.ListPublicBatches)
	// website top banner: admin edits it; the public website reads it (no auth)
	mux.Handle("GET /api/v1/admin/site/banner", authMiddleware.RequireAuth(http.HandlerFunc(siteBannerHandler.GetSiteBanner)))
	mux.Handle("PUT /api/v1/admin/site/banner", authMiddleware.RequireAuth(http.HandlerFunc(siteBannerHandler.SaveSiteBanner)))
	mux.HandleFunc("GET /api/v1/site/banner", siteBannerHandler.GetPublicBanner)
	mux.Handle("GET /api/v1/admin/diagnostic/results", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.ListResults)))
	mux.Handle("GET /api/v1/admin/diagnostic/results/{id}", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.GetResult)))
	mux.Handle("PATCH /api/v1/admin/diagnostic/results/{id}/lock", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.LockResult)))
	mux.Handle("POST /api/v1/admin/diagnostic/results/{id}/email", limit(30)(authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.EmailResult))))
	mux.Handle("GET /api/v1/admin/people", authMiddleware.RequireAuth(http.HandlerFunc(adminHandler.ListAdminPeople)))
	mux.Handle("GET /api/v1/admin/dashboard", authMiddleware.RequireAuth(http.HandlerFunc(adminHandler.GetAdminDashboard)))

	// post routes (login required)
	mux.Handle("POST /api/v1/posts", authMiddleware.RequireAuth(http.HandlerFunc(postHandler.CreatePost)))
	mux.Handle("GET /api/v1/posts", authMiddleware.RequireAuth(http.HandlerFunc(postHandler.ListFeed)))
	mux.Handle("DELETE /api/v1/posts/{id}", authMiddleware.RequireAuth(http.HandlerFunc(postHandler.DeletePost)))

	// course routes (create/list all: admin only; edit/delete/status/visibility/new batch: course owner; checked in the service)
	mux.Handle("POST /api/v1/courses", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.CreateCourse)))
	mux.Handle("GET /api/v1/courses", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.ListCourses)))
	mux.Handle("GET /api/v1/courses/{id}", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.GetCourse)))
	mux.Handle("PATCH /api/v1/courses/{id}", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.UpdateCourse)))
	mux.Handle("DELETE /api/v1/courses/{id}", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.DeleteCourse)))
	mux.Handle("PATCH /api/v1/courses/{id}/status", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.UpdateCourseStatus)))
	mux.Handle("PATCH /api/v1/courses/{id}/visibility", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.UpdateCourseVisibility)))
	mux.Handle("POST /api/v1/courses/{id}/batches", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.CreateBatch)))
	mux.Handle("GET /api/v1/courses/{id}/batches", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.ListLiveBatches)))
	mux.Handle("GET /api/v1/me/courses", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.ListMyCourses)))
	mux.Handle("GET /api/v1/me/videos", authMiddleware.RequireAuth(http.HandlerFunc(learningHandler.ListMyVideos)))
	mux.Handle("GET /api/v1/me/quizzes", authMiddleware.RequireAuth(http.HandlerFunc(learningHandler.ListMyQuizzes)))
	mux.Handle("GET /api/v1/me/progress", authMiddleware.RequireAuth(http.HandlerFunc(learningHandler.GetMyProgress)))
	mux.Handle("GET /api/v1/catalog/courses", authMiddleware.RequireAuth(http.HandlerFunc(courseHandler.ListCatalog)))

	// student progress for instructors (instructor or admin; only students enrolled in the caller's own courses, checked in the service)
	mux.Handle("GET /api/v1/instructor/students", authMiddleware.RequireAuth(http.HandlerFunc(studentHandler.ListStudents)))
	mux.Handle("GET /api/v1/instructor/students/{id}", authMiddleware.RequireAuth(http.HandlerFunc(studentHandler.GetStudent)))

	// exam routes (any logged-in user)
	mux.Handle("GET /api/v1/exams", authMiddleware.RequireAuth(http.HandlerFunc(examHandler.ListExams)))

	// diagnostic tests and results (any logged-in user lists tests and saves; admins list results)
	mux.Handle("POST /api/v1/diagnostic/results", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.SaveResult)))
	mux.Handle("GET /api/v1/diagnostic/status", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.Status)))
	mux.Handle("GET /api/v1/diagnostic/tests", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.ListTests)))
	mux.Handle("GET /api/v1/diagnostic/tests/{slug}", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.GetTest)))
	mux.Handle("GET /api/v1/diagnostic/tests/{slug}/questions", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.GetQuestions)))
	mux.Handle("GET /api/v1/diagnostic/tests/{slug}/result", authMiddleware.RequireAuth(http.HandlerFunc(diagnosticHandler.GetMyResult)))

	// enrollment routes (admin only, checked in the service)
	mux.Handle("POST /api/v1/enrollments", authMiddleware.RequireAuth(http.HandlerFunc(enrollmentHandler.CreateEnrollment)))
	mux.Handle("GET /api/v1/enrollments", authMiddleware.RequireAuth(http.HandlerFunc(enrollmentHandler.ListEnrollments)))
	mux.Handle("PATCH /api/v1/enrollments/{id}", authMiddleware.RequireAuth(http.HandlerFunc(enrollmentHandler.UpdateEnrollmentStatus)))

	// lessons (chapters) and their PDF notes (course owner writes; owner and enrolled students read)
	mux.Handle("POST /api/v1/courses/{id}/lessons", authMiddleware.RequireAuth(http.HandlerFunc(lessonHandler.CreateLesson)))
	mux.Handle("GET /api/v1/courses/{id}/lessons", authMiddleware.RequireAuth(http.HandlerFunc(lessonHandler.ListLessons)))
	mux.Handle("PATCH /api/v1/lessons/{id}", authMiddleware.RequireAuth(http.HandlerFunc(lessonHandler.UpdateLesson)))
	mux.Handle("DELETE /api/v1/lessons/{id}", authMiddleware.RequireAuth(http.HandlerFunc(lessonHandler.DeleteLesson)))
	mux.Handle("POST /api/v1/lessons/{id}/notes", authMiddleware.RequireAuth(http.HandlerFunc(noteHandler.UploadNote)))
	mux.Handle("GET /api/v1/courses/{id}/notes", authMiddleware.RequireAuth(http.HandlerFunc(noteHandler.ListNotes)))
	mux.Handle("GET /api/v1/notes/{id}/file", authMiddleware.RequireAuth(http.HandlerFunc(noteHandler.DownloadNote)))
	mux.Handle("PATCH /api/v1/notes/{id}", authMiddleware.RequireAuth(http.HandlerFunc(noteHandler.UpdateNote)))
	mux.Handle("DELETE /api/v1/notes/{id}", authMiddleware.RequireAuth(http.HandlerFunc(noteHandler.DeleteNote)))

	// lesson videos (course owner's browser transcodes to HLS, uploads straight to the bucket with a signed form, then confirms)
	mux.Handle("POST /api/v1/lessons/{id}/videos", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.RequestUpload)))
	mux.Handle("POST /api/v1/videos/{id}/upload", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.RenewUpload)))
	mux.Handle("POST /api/v1/videos/{id}/confirm", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.ConfirmUpload)))
	mux.Handle("GET /api/v1/videos/{id}", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.GetVideo)))
	mux.Handle("PATCH /api/v1/videos/{id}", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.UpdateVideo)))
	mux.Handle("DELETE /api/v1/videos/{id}", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.DeleteVideo)))
	// playback: signed CDN URL + video lists for owners and students
	mux.Handle("GET /api/v1/videos/{id}/stream", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.StreamVideo)))
	mux.Handle("PUT /api/v1/videos/{id}/progress", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.SaveVideoProgress)))
	mux.Handle("PUT /api/v1/videos/{id}/completion", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.SetVideoCompletion)))
	mux.HandleFunc("GET /api/v1/videos/{id}/hls/{file}", videoHandler.VideoPlaylist) // no auth: the signed query is the credential
	mux.Handle("GET /api/v1/lessons/{id}/videos", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.ListLessonVideos)))
	mux.Handle("GET /api/v1/courses/{id}/videos", authMiddleware.RequireAuth(http.HandlerFunc(videoHandler.ListCourseVideos)))

	// quizzes in courses (course owner creates and edits; enrolled students take them)
	mux.Handle("POST /api/v1/courses/{id}/quizzes", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.CreateQuiz)))
	mux.Handle("GET /api/v1/courses/{id}/quizzes", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.ListQuizzes)))
	mux.Handle("PATCH /api/v1/quizzes/{id}/status", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.UpdateQuizStatus)))
	mux.Handle("GET /api/v1/quizzes/{id}", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.GetQuiz)))
	mux.Handle("PATCH /api/v1/quizzes/{id}", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.UpdateQuiz)))
	mux.Handle("DELETE /api/v1/quizzes/{id}", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.DeleteQuiz)))
	mux.Handle("POST /api/v1/quizzes/{id}/attempts", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.SubmitAttempt)))
	mux.Handle("POST /api/v1/quizzes/{id}/check", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.CheckAnswer)))
	mux.Handle("POST /api/v1/quizzes/{id}/submit", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.SubmitMockTest)))
	mux.Handle("GET /api/v1/quizzes/{id}/attempts", authMiddleware.RequireAuth(http.HandlerFunc(quizHandler.ListAttempts)))

	// flashcards (course owner writes decks and cards; students study and rate them)
	mux.Handle("GET /api/v1/courses/{id}/flashcard-decks", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.ListCourseDecks)))
	mux.Handle("POST /api/v1/courses/{id}/flashcard-decks", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.CreateDeck)))
	mux.Handle("PATCH /api/v1/flashcard-decks/{id}", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.UpdateDeckStatus)))
	mux.Handle("PUT /api/v1/flashcard-decks/{id}/tiers", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.SetDeckTiers)))
	mux.Handle("PUT /api/v1/flashcard-decks/{id}/free", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.SetDeckFree)))
	mux.Handle("DELETE /api/v1/flashcard-decks/{id}", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.DeleteDeck)))
	mux.Handle("GET /api/v1/flashcard-decks/{id}/cards", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.ListDeckCards)))
	mux.Handle("POST /api/v1/flashcard-decks/{id}/cards", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.CreateCard)))
	mux.Handle("GET /api/v1/flashcard-decks/{id}/session", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.DeckSession)))
	mux.Handle("PATCH /api/v1/flashcards/{id}", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.UpdateCard)))
	mux.Handle("DELETE /api/v1/flashcards/{id}", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.DeleteCard)))
	mux.Handle("PUT /api/v1/flashcards/{id}/review", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.ReviewCard)))
	mux.Handle("GET /api/v1/me/flashcards", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.ListMyFlashcards)))
	mux.Handle("GET /api/v1/me/flashcards/session", authMiddleware.RequireAuth(http.HandlerFunc(flashcardHandler.MixSession)))

	srv := http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      middleware.CORS(cfg.CORSAllowedOrigins, mux),
		ReadTimeout:  time.Second * 10,
		WriteTimeout: time.Second * 30,
		IdleTimeout:  time.Second * 60,
	}
	go func() {
		log.Printf("server is listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}
	}()

	<-ctx.Done()
	// escape hatch double ctrl+c
	stop()

	logger.Info("shutting down...")
	srvShutdownCtx, cancel := context.WithTimeout(context.Background(), serverShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(srvShutdownCtx); err != nil {
		logger.Error("server shutdown failed", "err", err)
	}

	// let queued emails finish sending before the process exits
	emailShutdownCtx, cancelEmail := context.WithTimeout(context.Background(), serverShutdownTimeout)
	defer cancelEmail()
	if err := emailQueue.Shutdown(emailShutdownCtx); err != nil {
		logger.Error("email queue did not drain", "err", err)
	}

	// ctx is already cancelled, so video maintenance is stopping; wait for it before closing the DB
	<-videoMaintenanceDone
	if err := videoStore.Close(); err != nil {
		logger.Error("closing video storage client failed", "err", err)
	}
	if err := pdfStore.Close(); err != nil {
		logger.Error("closing storage client failed", "err", err)
	}
	db.Close()
	logger.Info("bye")
}
