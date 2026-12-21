package publicationsservice

import (
	"panda/apigateway/helpers"
	codebookModels "panda/apigateway/services/codebook-service/models"

	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog/log"
)

// exportPageSize fetches every row in one page for CSV exports.
const exportPageSize = 1_000_000

// GetResearchersAsCsv Get researchers as CSV godoc
// @Summary Get researchers as CSV
// @Description CSV header: Last Name,First Name,Identification Number,ORCID,Scopus ID,ResearcherID,Citizenship,UID
// @Tags Researchers
// @Security BearerAuth
// @Param search query string false "search"
// @Produce text/csv
// @Success 200 "CSV file"
// @Failure 500 "Internal Server Error"
// @Router /v1/researchers/export [get]
func (h *PublicationsHandlers) GetResearchersAsCsv() echo.HandlerFunc {

	return func(c echo.Context) error {

		researchers, _, err := h.PublicationsService.GetResearchers(c.QueryParam("search"), 1, exportPageSize, nil)
		if err != nil {
			log.Error().Err(err).Msg("Error getting researchers for CSV export")
			return echo.ErrInternalServerError
		}

		header := []string{"Last Name", "First Name", "Identification Number", "ORCID", "Scopus ID", "ResearcherID", "Citizenship", "UID"}
		rows := make([][]string, 0, len(researchers))
		for _, r := range researchers {
			rows = append(rows, []string{
				r.LastName,
				r.FirstName,
				derefStr(r.IdentificationNumber),
				derefStr(r.ORCID),
				derefStr(r.ScopusId),
				derefStr(r.ResearcherID),
				codebookName(r.Citizenship),
				r.Uid,
			})
		}

		return helpers.WriteCsvAttachment(c, "researchers", header, rows)
	}
}

// GetGrantsAsCsv Get grants as CSV godoc
// @Summary Get grants as CSV
// @Description CSV header: Code,Name,Grant Group,UID
// @Tags Grants
// @Security BearerAuth
// @Param search query string false "search"
// @Produce text/csv
// @Success 200 "CSV file"
// @Failure 500 "Internal Server Error"
// @Router /v1/grants/export [get]
func (h *PublicationsHandlers) GetGrantsAsCsv() echo.HandlerFunc {

	return func(c echo.Context) error {

		facilityCode := c.Get("facilityCode").(string)

		grants, _, err := h.PublicationsService.GetGrants(c.QueryParam("search"), 1, exportPageSize, facilityCode)
		if err != nil {
			log.Error().Err(err).Msg("Error getting grants for CSV export")
			return echo.ErrInternalServerError
		}

		header := []string{"Code", "Name", "Grant Group", "UID"}
		rows := make([][]string, 0, len(grants))
		for _, g := range grants {
			rows = append(rows, []string{g.Code, g.Name, codebookName(g.GrantGroup), g.Uid})
		}

		return helpers.WriteCsvAttachment(c, "grants", header, rows)
	}
}

func codebookName(cb *codebookModels.Codebook) string {
	if cb == nil {
		return ""
	}
	return cb.Name
}
